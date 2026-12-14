// Package voice does local speech-to-text (whisper.cpp) and text-to-speech
// (edge-tts), using ffmpeg for audio conversion. Nothing here needs cgo.
package voice

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Transcriber converts audio files to text with whisper.cpp.
type Transcriber struct {
	CLI      string // whisper-cli executable
	Model    string // ggml model file
	Language string // "es", "en", "auto"…
	FFmpeg   string // ffmpeg executable

	server *warmServer // nil: whisper-cli per note
	log    *slog.Logger
}

// KeepLoaded starts whisper-server in the background with the model on the GPU, so
// notes don't wait for the model to load. Without whisper-server next to
// whisper-cli it does nothing. The server lives as long as ctx (and Mark).
func (t *Transcriber) KeepLoaded(ctx context.Context, log *slog.Logger) {
	exe := serverExe(t.CLI)
	if exe == "" {
		return
	}
	t.log = log
	t.server = &warmServer{exe: exe, model: t.Model, lang: t.Language, log: log}
	go func() {
		if _, err := t.server.ensure(ctx); err != nil {
			log.Warn("whisper-server not started; using whisper-cli per note", "err", err)
		}
	}()
}

// NewTranscriber validates paths; it returns (nil, nil) when cli or model are unset.
func NewTranscriber(cli, model, language, ffmpeg string) (*Transcriber, error) {
	if cli == "" || model == "" {
		return nil, nil
	}
	for _, p := range []string{cli, model} {
		if _, err := os.Stat(p); err != nil {
			return nil, fmt.Errorf("voice: %w", err)
		}
	}
	if language == "" {
		language = "es"
	}
	ff, err := lookFFmpeg(ffmpeg)
	if err != nil {
		return nil, err
	}
	return &Transcriber{CLI: cli, Model: model, Language: language, FFmpeg: ff}, nil
}

func lookFFmpeg(configured string) (string, error) {
	if configured != "" {
		return configured, nil
	}
	p, err := exec.LookPath("ffmpeg")
	if err != nil {
		return "", errors.New("voice: ffmpeg not found in PATH")
	}
	return p, nil
}

// Transcribe returns the text spoken in the audio file at path (any format ffmpeg reads).
func (t *Transcriber) Transcribe(ctx context.Context, path string) (string, error) {
	wav, err := os.CreateTemp("", "mark-*.wav")
	if err != nil {
		return "", err
	}
	wav.Close()
	defer os.Remove(wav.Name())

	conv := exec.CommandContext(ctx, t.FFmpeg, "-y", "-loglevel", "error", "-i", path,
		"-ar", "16000", "-ac", "1", "-c:a", "pcm_s16le", wav.Name())
	hide(conv)
	if out, err := conv.CombinedOutput(); err != nil {
		return "", fmt.Errorf("ffmpeg: %v: %s", err, strings.TrimSpace(string(out)))
	}

	if t.server != nil {
		if _, err := t.server.ensure(ctx); err == nil {
			text, err := t.server.transcribe(ctx, wav.Name())
			if err == nil {
				return cleanTranscript(text), nil
			}
			t.log.Warn("whisper-server failed; using whisper-cli", "err", err)
		}
	}
	cmd := exec.CommandContext(ctx, t.CLI, "-m", t.Model, "-f", wav.Name(), "-l", t.Language, "-nt", "-np")
	cmd.Dir = filepath.Dir(t.CLI) // CUDA/ggml DLLs live next to the binary
	hide(cmd)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("whisper: %v: %s", err, tail(stderr.String(), 400))
	}
	return cleanTranscript(string(out)), nil
}

func cleanTranscript(s string) string {
	var lines []string
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || l == "[BLANK_AUDIO]" || l == "[Música]" || l == "[Music]" {
			continue
		}
		lines = append(lines, l)
	}
	return strings.Join(lines, " ")
}

func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return "…" + s[len(s)-n:]
	}
	return s
}

// Speaker turns text into speech with edge-tts (free neural voices, needs internet).
type Speaker struct {
	Python string // python executable with edge-tts installed
	Voice  string // e.g. es-MX-DaliaNeural
	FFmpeg string
}

// NewSpeaker returns (nil, nil) when no voice is configured.
func NewSpeaker(python, voiceName, ffmpeg string) (*Speaker, error) {
	if voiceName == "" {
		return nil, nil
	}
	if python == "" {
		python = "python"
	}
	ff, err := lookFFmpeg(ffmpeg)
	if err != nil {
		return nil, err
	}
	return &Speaker{Python: python, Voice: voiceName, FFmpeg: ff}, nil
}

// SynthesizeMP3 writes speech for text to an mp3 file and returns its path.
func (s *Speaker) SynthesizeMP3(ctx context.Context, text string) (string, error) {
	f, err := os.CreateTemp("", "mark-*.mp3")
	if err != nil {
		return "", err
	}
	f.Close()
	txt, err := os.CreateTemp("", "mark-*.txt")
	if err != nil {
		return "", err
	}
	defer os.Remove(txt.Name())
	txt.WriteString(text)
	txt.Close()

	cmd := exec.CommandContext(ctx, s.Python, "-m", "edge_tts", "--voice", s.Voice, "--file", txt.Name(), "--write-media", f.Name())
	hide(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		os.Remove(f.Name())
		return "", fmt.Errorf("edge-tts: %v: %s", err, tail(string(out), 400))
	}
	return f.Name(), nil
}

// SynthesizeVoiceNote writes speech as Ogg/Opus, the format of WhatsApp voice notes.
func (s *Speaker) SynthesizeVoiceNote(ctx context.Context, text string) (string, error) {
	mp3, err := s.SynthesizeMP3(ctx, text)
	if err != nil {
		return "", err
	}
	defer os.Remove(mp3)
	ogg := strings.TrimSuffix(mp3, ".mp3") + ".ogg"
	cmd := exec.CommandContext(ctx, s.FFmpeg, "-y", "-loglevel", "error", "-i", mp3, "-c:a", "libopus", "-b:a", "32k", "-ac", "1", "-ar", "48000", ogg)
	hide(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("ffmpeg opus: %v: %s", err, tail(string(out), 300))
	}
	return ogg, nil
}
