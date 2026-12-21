// Package desktop lets the owner talk to Mark at the PC: a floating bar opened with a
// hotkey to type or speak (recorded with ffmpeg, transcribed with whisper), short
// spoken replies (edge-tts + ffplay), and things opened on screen.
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
	"sync/atomic"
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
	DataDir     string // WebView2 profile for the bar
	Log         *slog.Logger

	mu       sync.Mutex
	queue    chan string
	playing  *exec.Cmd
	handlers Handlers

	keys     []int
	bar      *bar
	pressing atomic.Bool
	recMu    sync.Mutex
	rec      *recording
}

// Handlers receive what the owner says or types at the PC.
type Handlers struct {
	Speech func(text string) // a transcribed utterance
	Text   func(text string) // text typed in the bar
	Stop   func()            // the bar's stop button
}

// SetHandlers wires the bar and the hotkey to Mark.
func (d *Desktop) SetHandlers(h Handlers) {
	d.mu.Lock()
	d.handlers = h
	d.mu.Unlock()
}

func (d *Desktop) handler() Handlers {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.handlers
}

// HasBar reports whether the floating bar is up, so replies can go there.
func (d *Desktop) HasBar() bool { return d.bar != nil }

// Post shows a line on the bar.
func (d *Desktop) Post(kind, text string, options []string) {
	if d.bar != nil {
		d.bar.Post(kind, text, options)
	}
}

// Busy shows or clears the bar's working indicator.
func (d *Desktop) Busy(on bool) {
	if d.bar != nil {
		d.bar.Busy(on)
	}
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
	d.keys = keys
	d.queue = make(chan string, 32)
	go d.speakLoop(ctx)
	if b, err := startBar(d.DataDir, keys, d.Log, func(ev barEvent) { d.onBar(ctx, ev) }); err != nil {
		d.Log.Warn("bar unavailable; hotkey is push-to-talk only", "err", err)
		go d.listen(ctx, keys)
	} else {
		d.bar = b
		if !b.HasHotkey() {
			go d.pollHotkey(ctx)
		}
	}
	d.Log.Info("desktop ready", "hotkey", d.Hotkey, "mic", d.Mic, "bar", d.bar != nil)
	return nil
}

// holdDelay separates a tap (open the bar) from a hold (talk).
const holdDelay = 350 * time.Millisecond

func (d *Desktop) onBar(ctx context.Context, ev barEvent) {
	h := d.handler()
	switch ev.T {
	case "hotkey":
		d.pressed(ctx)
	case "send":
		d.StopSpeaking()
		if h.Text != nil {
			h.Text(ev.Text)
		}
	case "mic":
		d.recMu.Lock()
		on := d.rec != nil
		d.recMu.Unlock()
		if on {
			d.stopListening(ctx)
		} else {
			d.startListening(ctx)
		}
	case "stop":
		d.StopSpeaking()
		if h.Stop != nil {
			h.Stop()
		}
	case "open":
		if err := Open(ev.URL); err != nil {
			d.Log.Warn("open link", "err", err)
		}
	}
}

// pressed handles one hotkey press: a tap toggles the bar, a hold records until release.
func (d *Desktop) pressed(ctx context.Context) {
	if !d.pressing.CompareAndSwap(false, true) {
		return
	}
	defer d.pressing.Store(false)
	for end := time.Now().Add(holdDelay); time.Now().Before(end); time.Sleep(15 * time.Millisecond) {
		if !allDown(d.keys) {
			d.bar.Toggle()
			return
		}
	}
	d.bar.Show()
	d.startListening(ctx)
	for allDown(d.keys) && ctx.Err() == nil {
		time.Sleep(30 * time.Millisecond)
	}
	d.stopListening(ctx)
}

// pollHotkey stands in for RegisterHotKey when another app owns the combination.
func (d *Desktop) pollHotkey(ctx context.Context) {
	was := false
	for ctx.Err() == nil {
		down := allDown(d.keys)
		if down && !was {
			go d.pressed(ctx)
		}
		was = down
		time.Sleep(30 * time.Millisecond)
	}
}

func (d *Desktop) startListening(ctx context.Context) {
	d.recMu.Lock()
	defer d.recMu.Unlock()
	if d.rec != nil {
		return
	}
	d.StopSpeaking() // barge-in
	r, err := d.startRecording(ctx)
	if err != nil {
		d.Log.Error("start recording", "err", err)
		d.bar.Post("error", "Could not open the microphone: "+err.Error(), nil)
		return
	}
	d.rec = r
	d.bar.Listening(true)
}

func (d *Desktop) stopListening(ctx context.Context) {
	d.recMu.Lock()
	r := d.rec
	d.rec = nil
	d.recMu.Unlock()
	if r == nil {
		return
	}
	d.bar.Listening(false)
	if time.Since(r.start) >= 500*time.Millisecond {
		d.bar.Transcribing()
	}
	go func() {
		text := d.finish(ctx, r)
		d.bar.Listening(false) // restore the placeholder
		if text == "" {
			return
		}
		d.bar.Heard(text)
		if h := d.handler(); h.Speech != nil {
			h.Speech(text)
		}
	}()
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
			go func() {
				if text := d.finish(ctx, r); text != "" {
					if h := d.handler(); h.Speech != nil {
						h.Speech(text)
					}
				}
			}()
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

// finish stops a recording and returns its transcript ("" for taps and silence).
func (d *Desktop) finish(ctx context.Context, r *recording) string {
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
		return "" // accidental tap
	}
	text, err := d.Transcriber.Transcribe(ctx, r.path)
	if err != nil {
		d.Log.Error("transcribe mic", "err", err)
		return ""
	}
	text = strings.TrimSpace(text)
	if phantom(text) {
		d.Log.Info("ignored a phantom transcript", "text", text)
		return ""
	}
	if text != "" {
		d.Log.Info("heard", "text", text)
	}
	return text
}

// phantoms are what whisper tends to "hear" in silence or background noise.
var phantoms = []string{
	"gracias por ver el video", "gracias por ver", "suscríbete",
	"thanks for watching", "thank you for watching", "[música]", "(música)", "[silencio]",
}

func phantom(text string) bool {
	t := strings.ToLower(strings.Trim(text, " .!¡¿?"))
	if t == "" {
		return true
	}
	if strings.Contains(t, "amara.org") || strings.HasPrefix(t, "subtítulos realizados por") {
		return true
	}
	for _, p := range phantoms {
		if t == p || (strings.Contains(t, p) && len(t) < len(p)+25) {
			return true
		}
	}
	return false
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

// HotkeyRegistered reports whether Mark owns the hotkey (else it polls the keys,
// and the app that owns it also gets them).
func (d *Desktop) HotkeyRegistered() bool { return d.bar != nil && d.bar.HasHotkey() }
