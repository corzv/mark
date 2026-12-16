package ui

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mark/internal/bridge"
	"mark/internal/store"
)

type fakeBridge struct {
	sent   []string
	killed string
}

func (f *fakeBridge) Kill(reason string) { f.killed = reason }

func (f *fakeBridge) Snapshot() bridge.Snapshot { return bridge.Snapshot{Account: "personal"} }
func (f *fakeBridge) Resolve(string) bool       { return false }
func (f *fakeBridge) HandleBar(t string)        { f.sent = append(f.sent, t) }
func (f *fakeBridge) StopTask() bool            { return false }
func (f *fakeBridge) Command(t string) []string {
	f.sent = append(f.sent, t)
	return []string{"ok " + t}
}
func (f *fakeBridge) Team() (bridge.TeamView, error)           { return bridge.TeamView{}, nil }
func (f *fakeBridge) SetGrants(string, []string, string) error { return nil }
func (f *fakeBridge) SetGitHub(string, string) error           { return nil }
func (f *fakeBridge) Avatar(string) (string, error)            { return "", os.ErrNotExist }
func (f *fakeBridge) SendOnboarding(name string, _ bool, _ string) (string, error) {
	return "sent to " + name, nil
}
func (f *fakeBridge) SavePerson(name, phone, code string) (store.Person, error) {
	return store.Person{Name: name, Phone: phone}, nil
}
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

func TestKillFontsAndHours(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fb := &fakeBridge{}
	s := &Server{Bridge: fb, Store: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if err := s.Start(ctx, dir); err != nil {
		t.Fatal(err)
	}
	info, _ := ReadInfo(dir)
	if r, _ := http.Get(info.URL + "/fonts/geist.woff2"); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("font without token: %d", r.StatusCode)
	}
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	r, _ := c.Get(info.URL + "/?t=" + info.Token)
	if csp := r.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "font-src 'self'") {
		t.Fatalf("csp: %q", csp)
	}
	for _, f := range []string{"geist.woff2", "geist-mono.woff2", "silkscreen.woff2"} {
		r, _ := c.Get(info.URL + "/fonts/" + f)
		if r.StatusCode != http.StatusOK || r.Header.Get("Content-Type") != "font/woff2" {
			t.Fatalf("font %s: %d %s", f, r.StatusCode, r.Header.Get("Content-Type"))
		}
	}
	if r, _ := c.Get(info.URL + "/fonts/OFL-geist.txt"); r.StatusCode != http.StatusNotFound {
		t.Fatalf("non-font file: %d", r.StatusCode)
	}

	if r, _ := c.Post(info.URL+"/api/kill", "application/json", nil); r.StatusCode != http.StatusForbidden || fb.killed != "" {
		t.Fatalf("kill without X-Mark: %d %q", r.StatusCode, fb.killed)
	}
	if r, _ := c.Get(info.URL + "/api/kill"); r.StatusCode != http.StatusMethodNotAllowed || fb.killed != "" {
		t.Fatalf("kill by GET: %d", r.StatusCode)
	}
	req, _ := http.NewRequest("POST", info.URL+"/api/kill", nil)
	req.Header.Set("X-Mark", "1")
	if r, _ := c.Do(req); r.StatusCode != http.StatusOK || fb.killed == "" {
		t.Fatalf("kill: %d %q", r.StatusCode, fb.killed)
	}

	r, _ = c.Get(info.URL + "/api/state")
	var state struct {
		Today struct {
			Turns int   `json:"turns"`
			Hours []int `json:"hours"`
		} `json:"today"`
	}
	if err := json.NewDecoder(r.Body).Decode(&state); err != nil {
		t.Fatal(err)
	}
	if len(state.Today.Hours) != 24 {
		t.Fatalf("hours: %v", state.Today.Hours)
	}
}

func TestCommandAndShutdown(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fb := &fakeBridge{}
	stopped := make(chan struct{})
	s := &Server{Bridge: fb, Store: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Shutdown: func() { close(stopped) }}
	if err := s.Start(ctx, dir); err != nil {
		t.Fatal(err)
	}
	info, _ := ReadInfo(dir)
	post := func(path, auth, body string) *http.Response {
		req, _ := http.NewRequest("POST", info.URL+path, strings.NewReader(body))
		req.Header.Set("X-Mark", "1")
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := post("/api/shutdown", "wrong", ""); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("shutdown with a wrong token: %d", r.StatusCode)
	}
	r := post("/api/command", info.Token, `{"text":"/clear"}`)
	var out struct{ Replies []string }
	if err := json.NewDecoder(r.Body).Decode(&out); err != nil || len(out.Replies) != 1 || out.Replies[0] != "ok /clear" {
		t.Fatalf("command: %v %v", out, err)
	}
	if r := post("/api/shutdown", info.Token, ""); r.StatusCode != http.StatusOK {
		t.Fatalf("shutdown: %d", r.StatusCode)
	}
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown not called")
	}
}
