package ui

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"path/filepath"
	"strings"
	"testing"

	"mark/internal/bridge"
	"mark/internal/store"
)

type fakeBridge struct{ sent []string }

func (f *fakeBridge) Snapshot() bridge.Snapshot { return bridge.Snapshot{Account: "personal"} }
func (f *fakeBridge) Resolve(string) bool       { return false }
func (f *fakeBridge) HandleBar(t string)        { f.sent = append(f.sent, t) }
func (f *fakeBridge) StopTask() bool            { return false }
func (f *fakeBridge) AddNote(raw string) (store.Note, error) {
	return store.Note{Text: raw}, nil
}

func TestWindowServerNeedsTokenAndHeader(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &Server{Bridge: &fakeBridge{}, Store: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if err := s.Start(ctx, dir); err != nil {
		t.Fatal(err)
	}
	info, err := ReadInfo(dir)
	if err != nil {
		t.Fatal(err)
	}
	if r, _ := http.Get(info.URL + "/api/state"); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no token: %d", r.StatusCode)
	}
	if r, _ := http.Get(info.URL + "/?t=wrong"); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong token: %d", r.StatusCode)
	}
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	if r, _ := c.Get(info.URL + "/?t=" + info.Token); r.StatusCode != http.StatusOK {
		t.Fatalf("token: %d", r.StatusCode)
	}
	if r, _ := c.Get(info.URL + "/api/state"); r.StatusCode != http.StatusOK {
		t.Fatalf("cookie: %d", r.StatusCode)
	}
	if r, _ := c.Post(info.URL+"/api/notes", "application/json", strings.NewReader(`{"text":"x"}`)); r.StatusCode != http.StatusForbidden {
		t.Fatalf("post without X-Mark: %d", r.StatusCode)
	}
	req, _ := http.NewRequest("POST", info.URL+"/api/notes", strings.NewReader(`{"text":"x"}`))
	req.Header.Set("X-Mark", "1")
	if r, _ := c.Do(req); r.StatusCode != http.StatusOK {
		t.Fatalf("post: %d", r.StatusCode)
	}
	req, _ = http.NewRequest("GET", info.URL+"/api/state", nil)
	req.Host = "evil.example:80"
	if r, _ := c.Do(req); r.StatusCode != http.StatusForbidden {
		t.Fatalf("rebinding: %d", r.StatusCode)
	}
}
