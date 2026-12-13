// Package desktop lets the owner talk to Mark at the PC: hold a hotkey to speak
// (recorded with ffmpeg, transcribed with whisper), hear short spoken replies
// (edge-tts + ffplay), and have things opened on screen.
package desktop

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"mark/internal/voice"
)

// Desktop is the local voice loop.
type Desktop struct {
	Hotkey      string // e.g. "ctrl+alt+m"
	Mic         string // dshow device name; empty = first microphone
	FFmpeg      string
	FFplay      string
	Transcriber *voice.Transcriber
	Speaker     *voice.Speaker
	OnSpeech    func(text string) // receives each transcribed utterance
	Log         *slog.Logger

	mu       sync.Mutex
	queue    chan string
	playing  *exec.Cmd
	stopping bool
}

// Start validates the setup and begins listening for the hotkey and speaking queued text.
func (d *Desktop) Start(ctx context.Context) error {
	if d.Transcriber == nil {
		return errors.New("desktop voice needs voice.whisper_cli and voice.whisper_model")
	}
	keys, err := parseHotkey(d.Hotkey)
	if err != nil {
		return err
	}
	if d.FFmpeg == "" {
		d.FFmpeg = "ffmpeg"
	}
	if d.FFplay == "" {
		d.FFplay = "ffplay"
	}
	if d.Mic == "" {
		if d.Mic, err = firstMic(ctx, d.FFmpeg); err != nil {
			return err
		}
	}
	d.queue = make(chan string, 32)
	go d.speakLoop(ctx)
	go d.listen(ctx, keys)
	d.Log.Info("desktop voice ready", "hotkey", d.Hotkey, "mic", d.Mic)
	return nil
}

// Say queues text to be spoken. Code blocks and markdown are stripped.
func (d *Desktop) Say(text string) {
	if d.Speaker == nil || d.queue == nil {
		return
	}
	if t := speakable(text); t != "" {
		select {
		case d.queue <- t:
		default:
			d.Log.Warn("speech queue full; dropping")
		}
	}
}

// StopSpeaking interrupts the current utterance and drops the queue.
func (d *Desktop) StopSpeaking() {
drain:
	for {
		select {
		case <-d.queue:
		default:
			break drain
		}
	}
	d.mu.Lock()
	if d.playing != nil && d.playing.Process != nil {
		_ = d.playing.Process.Kill()
	}
	d.mu.Unlock()
}

func (d *Desktop) speakLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case text := <-d.queue:
			mp3, err := d.Speaker.SynthesizeMP3(ctx, text)
			if err != nil {
				d.Log.Error("tts", "err", err)
				continue
			}
			cmd := exec.CommandContext(ctx, d.FFplay, "-nodisp", "-autoexit", "-loglevel", "quiet", mp3)
			hideWindow(cmd)
			d.mu.Lock()
			d.playing = cmd
			d.mu.Unlock()
			_ = cmd.Run()
			d.mu.Lock()
			d.playing = nil
			d.mu.Unlock()
			os.Remove(mp3)
		}
	}
}

// listen polls the hotkey: press starts recording, release stops and transcribes.
func (d *Desktop) listen(ctx context.Context, keys []int) {
	tick := time.NewTicker(30 * time.Millisecond)
	defer tick.Stop()
	var rec *recording
	for {
		select {
		case <-ctx.Done():
			if rec != nil {
				rec.cancel()
			}
			return
		case <-tick.C:
		}
		down := allDown(keys)
		switch {
		case down && rec == nil:
			d.StopSpeaking() // barge-in
			r, err := d.startRecording(ctx)
			if err != nil {
				d.Log.Error("start recording", "err", err)
				time.Sleep(time.Second)
				continue
			}
			rec = r
		case !down && rec != nil:
			r := rec
			rec = nil
			go d.finish(ctx, r)
		}
	}
}

type recording struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	path   string
	start  time.Time
	cancel context.CancelFunc
}

func (d *Desktop) startRecording(ctx context.Context) (*recording, error) {
	f, err := os.CreateTemp("", "mark-mic-*.wav")
	if err != nil {
		return nil, err
	}
	f.Close()
	rctx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(rctx, d.FFmpeg, "-y", "-loglevel", "error", "-f", "dshow", "-i", "audio="+d.Mic,
		"-ac", "1", "-ar", "16000", "-c:a", "pcm_s16le", f.Name())
	hideWindow(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	return &recording{cmd: cmd, stdin: stdin, path: f.Name(), start: time.Now(), cancel: cancel}, nil
}

func (d *Desktop) finish(ctx context.Context, r *recording) {
	defer os.Remove(r.path)
	defer r.cancel()
	_, _ = r.stdin.Write([]byte("q")) // ask ffmpeg to finalize the wav
	done := make(chan struct{})
	go func() { _ = r.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		r.cancel()
		<-done
	}
	if time.Since(r.start) < 500*time.Millisecond {
		return // accidental tap
	}
	text, err := d.Transcriber.Transcribe(ctx, r.path)
	if err != nil {
		d.Log.Error("transcribe mic", "err", err)
		return
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	d.Log.Info("heard", "text", text)
	if d.OnSpeech != nil {
		d.OnSpeech(text)
	}
}

var micRe = regexp.MustCompile(`"([^"]+)" \(audio\)`)

func firstMic(ctx context.Context, ffmpeg string) (string, error) {
	cmd := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-list_devices", "true", "-f", "dshow", "-i", "dummy")
	hideWindow(cmd)
	out, _ := cmd.CombinedOutput() // exits non-zero by design
	if m := micRe.FindSubmatch(out); m != nil {
		return string(m[1]), nil
	}
	return "", errors.New("no microphone found (set desktop.mic)")
}

var (
	codeBlockRe = regexp.MustCompile("(?s)```.*?```")
	urlRe       = regexp.MustCompile(`https?://\S+`)
	markRe      = regexp.MustCompile("[*_`#>]")
)

// speakable turns chat text into something pleasant to hear.
func speakable(text string) string {
	t := codeBlockRe.ReplaceAllString(text, " (te dejo el código en el chat) ")
	t = urlRe.ReplaceAllString(t, "el enlace")
	t = markRe.ReplaceAllString(t, "")
	return strings.Join(strings.Fields(t), " ")
}

var blockedExt = map[string]bool{
	".exe": true, ".bat": true, ".cmd": true, ".ps1": true, ".vbs": true, ".vbe": true, ".js": true, ".jse": true,
	".wsf": true, ".msi": true, ".msp": true, ".lnk": true, ".com": true, ".scr": true, ".hta": true, ".jar": true,
	".reg": true, ".cpl": true, ".pif": true, ".application": true, ".appref-ms": true,
}

// Open shows a file or an http(s) URL with its default app. Executables are refused.
func Open(target string) error {
	target = strings.TrimSpace(target)
	if u, err := url.Parse(target); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
		return openDefault(target)
	}
	abs, err := filepath.Abs(target)
	if err != nil {
		return err
	}
	if _, err := os.Stat(abs); err != nil {
		return err
	}
	if blockedExt[strings.ToLower(filepath.Ext(abs))] {
		return fmt.Errorf("refusing to open executable file type %s", filepath.Ext(abs))
	}
	return openDefault(abs)
}
