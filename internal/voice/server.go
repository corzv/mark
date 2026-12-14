package voice

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

// warmServer keeps whisper-server running with the model already on the GPU (with
// the same beam search as whisper-cli, which transcribes better), so a
// voice note only pays for the transcription. Starting whisper-cli for each note
// loads the 570 MB model every time: about 3 s when the file is cached, 20 s or
// more when Windows dropped it from the cache or the GPU is busy.
type warmServer struct {
	exe, model, lang string
	log              *slog.Logger

	mu      sync.Mutex
	url     string // "" while not running
	cmd     *exec.Cmd
	backoff time.Time // no restart before this
}

// serverExe finds whisper-server next to whisper-cli.
func serverExe(cli string) string {
	name := "whisper-server"
	if filepath.Ext(cli) == ".exe" {
		name += ".exe"
	}
	p := filepath.Join(filepath.Dir(cli), name)
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
}

// start launches the server and waits until it answers. Callers hold s.mu.
func (s *warmServer) start(ctx context.Context) error {
	if time.Now().Before(s.backoff) {
		return errors.New("whisper-server restarting later")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	cmd := exec.CommandContext(ctx, s.exe, "-m", s.model, "-l", s.lang, "-nt", "-bs", "5", "-bo", "5", "--host", "127.0.0.1", "--port", fmt.Sprint(port))
	cmd.Dir = filepath.Dir(s.exe) // CUDA/ggml DLLs live next to the binary
	hide(cmd)
	if err := cmd.Start(); err != nil {
		s.backoff = time.Now().Add(time.Minute)
		return err
	}
	killWithParent(cmd) // never leave it holding VRAM after Mark exits
	url := fmt.Sprintf("http://127.0.0.1:%d", port)
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
		s.mu.Lock()
		if s.cmd == cmd {
			s.url, s.cmd = "", nil
		}
		s.mu.Unlock()
	}()
	client := http.Client{Timeout: time.Second}
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-exited:
			s.backoff = time.Now().Add(time.Minute)
			return errors.New("whisper-server exited while starting")
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
		if resp, err := client.Get(url + "/"); err == nil {
			resp.Body.Close()
			s.url, s.cmd = url, cmd
			return nil
		}
	}
	_ = cmd.Process.Kill()
	s.backoff = time.Now().Add(time.Minute)
	return errors.New("whisper-server did not start in time")
}

// ensure starts the server if it isn't running and returns its URL.
func (s *warmServer) ensure(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.url != "" {
		return s.url, nil
	}
	if err := s.start(ctx); err != nil {
		return "", err
	}
	s.log.Info("whisper-server ready", "url", s.url)
	return s.url, nil
}

// transcribe sends a 16 kHz WAV to the server.
func (s *warmServer) transcribe(ctx context.Context, wav string) (string, error) {
	s.mu.Lock()
	url := s.url
	s.mu.Unlock()
	if url == "" {
		return "", errors.New("whisper-server not running")
	}
	f, err := os.Open(wav)
	if err != nil {
		return "", err
	}
	defer f.Close()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, _ := mw.CreateFormFile("file", "audio.wav")
	if _, err := io.Copy(part, f); err != nil {
		return "", err
	}
	_ = mw.WriteField("response_format", "text")
	_ = mw.WriteField("language", s.lang)
	_ = mw.Close()
	rctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	req, _ := http.NewRequestWithContext(rctx, http.MethodPost, url+"/inference", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("whisper-server: %s: %s", resp.Status, tail(string(out), 200))
	}
	return string(out), nil
}
