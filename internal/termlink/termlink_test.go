package termlink

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"mark/internal/bridge"
	"mark/internal/term"
)

type said struct {
	mu   sync.Mutex
	msgs []string
}

func (s *said) say(m string) { s.mu.Lock(); s.msgs = append(s.msgs, m); s.mu.Unlock() }
func (s *said) all() string  { s.mu.Lock(); defer s.mu.Unlock(); return strings.Join(s.msgs, "\n---\n") }

func waitFor(t *testing.T, what string, d time.Duration, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestParseKeys(t *testing.T) {
	got, err := parseKeys("1 Enter esc ctrl+c abajo hola")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"1", "\r", "\x1b", "\x03", "\x1b[B", "hola"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("%q", got)
	}
	if _, err := parseKeys("  "); err == nil {
		t.Fatal("empty keys accepted")
	}
}

func TestCommandOutput(t *testing.T) {
	screen := "PS C:\\x> old\nold out\nPS C:\\x> git status\nOn branch main\nnothing to commit\nPS C:\\x>"
	got := commandOutput(screen, "git status", false)
	if got != "```\nOn branch main\nnothing to commit\n```" {
		t.Fatalf("%q", got)
	}
	if got := commandOutput("PS C:\\x> cd y\nPS C:\\y>", "cd y", false); !strings.Contains(got, "sin salida") {
		t.Fatalf("%q", got)
	}
	if got := commandOutput("~\necho a\na", "echo a", true); got != "```\na\n```" {
		t.Fatalf("%q", got)
	}
}

func TestProjectDirName(t *testing.T) {
	if got := projectDirName(`C:\Users\a.b\dev_x`); got != "C--Users-a-b-dev-x" {
		t.Fatal(got)
	}
}

func TestTranscriptEvents(t *testing.T) {
	var s said
	l := &Link{Say: s.say, ProgressEvery: time.Hour}
	f := &follow{}
	var last time.Time
	lines := []string{
		`{"type":"user","message":{"content":"hola"}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Reviso el repo."},{"type":"tool_use","name":"WebFetch","input":{"url":"https://x.dev"}}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"ls"}}]}}`,
		`{"type":"assistant","isSidechain":true,"message":{"content":[{"type":"text","text":"subagente"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"AskUserQuestion","input":{"questions":[{"question":"¿Cuál?","options":[{"label":"A"},{"label":"B"}]}]}}]}}`,
	}
	for _, ln := range lines {
		l.transcriptEvent(f, []byte(ln), &last)
	}
	out := s.all()
	if !strings.Contains(out, "Reviso el repo.") || !strings.Contains(out, "⚙️") || strings.Contains(out, "subagente") {
		t.Fatalf("messages:\n%s", out)
	}
	if strings.Count(out, "⚙️") != 1 { // spaced by ProgressEvery
		t.Fatalf("progress not spaced:\n%s", out)
	}
	if !strings.Contains(out, "1. A") || !strings.Contains(out, "2. B") {
		t.Fatalf("question:\n%s", out)
	}
	if !f.tainted.Load() {
		t.Fatal("WebFetch did not taint the session")
	}
}

func newLink(t *testing.T, s *said) (*Link, *term.Manager) {
	t.Helper()
	if runtime.GOOS != "windows" || testing.Short() {
		t.Skip("needs Windows")
	}
	m := term.NewManager(t.TempDir(), "", nil)
	t.Cleanup(m.CloseAll)
	l := &Link{Terms: m, Say: s.say, ProgressEvery: time.Second, Log: m.Log}
	return l, m
}

func TestShellFollow(t *testing.T) {
	var s said
	l, m := newLink(t, &s)
	sess, err := m.Create(term.Spec{Cols: 100, Rows: 30})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "prompt", 20*time.Second, func() bool { return sess.Info().State == term.StatePrompt })
	if _, err := l.Attach(sess.Info().ID); err != nil {
		t.Fatal(err)
	}
	if sess.Info().Remote != "whatsapp" {
		t.Fatal("remote not set")
	}
	if err := l.Submit("echo hola-desde-whatsapp"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "command output on WhatsApp", 15*time.Second, func() bool { return strings.Contains(s.all(), "hola-desde-whatsapp") })
	if v, ok := l.Detach(); !ok || v.ID != sess.Info().ID || sess.Info().Remote != "" {
		t.Fatal("detach")
	}
}

func TestPermissionHook(t *testing.T) {
	var s said
	l, m := newLink(t, &s)
	var asked []string
	l.Approve = func(_ context.Context, tool string, input map[string]any, cwd string, tainted bool) (bridge.Verdict, string) {
		asked = append(asked, tool)
		switch tool {
		case "Bash":
			return bridge.VerdictApproved, ""
		case "Read":
			return bridge.VerdictAllowed, ""
		}
		return bridge.VerdictDenied, "denied by test"
	}
	sess, err := m.Create(term.Spec{Shell: "cmd", Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	id := sess.Info().ID
	hook := func(event, tool string) map[string]any {
		body, _ := json.Marshal(map[string]any{"hook_event_name": event, "tool_name": tool, "tool_input": map[string]any{"command": "ls"}})
		out, err := l.HandleHook(context.Background(), id, body)
		if err != nil {
			t.Fatal(err)
		}
		if len(out) == 0 {
			return nil
		}
		var v map[string]any
		_ = json.Unmarshal(out, &v)
		return v["hookSpecificOutput"].(map[string]any)
	}
	ask := func(tool string) map[string]any {
		if h := hook("PermissionRequest", tool); h != nil {
			return h["decision"].(map[string]any)
		}
		return nil
	}
	if d := ask("Bash"); d != nil {
		t.Fatalf("answered while not followed: %v", d)
	}
	if _, err := l.Attach(id); err != nil {
		t.Fatal(err)
	}
	if d := ask("Bash"); d["behavior"] != "allow" {
		t.Fatalf("Bash: %v", d)
	}
	if d := ask("Write"); d["behavior"] != "deny" || d["message"] != "denied by test" {
		t.Fatalf("Write: %v", d)
	}
	if d := ask("AskUserQuestion"); d != nil {
		t.Fatalf("questions are menus: %v", d)
	}
	if d := ask("Read"); d["behavior"] != "allow" {
		t.Fatalf("Read (policy allows): %v", d)
	}
	// PreToolUse: the policy's own allow leaves Claude Code's checks in place;
	// the owner's yes and any no are decisions.
	if h := hook("PreToolUse", "Read"); h != nil {
		t.Fatalf("PreToolUse Read: %v", h)
	}
	if h := hook("PreToolUse", "Bash"); h["permissionDecision"] != "allow" {
		t.Fatalf("PreToolUse Bash: %v", h)
	}
	if h := hook("PreToolUse", "Write"); h["permissionDecision"] != "deny" || h["permissionDecisionReason"] != "denied by test" {
		t.Fatalf("PreToolUse Write: %v", h)
	}
	if strings.Join(asked, ",") != "Bash,Write,Read,Read,Bash,Write" {
		t.Fatal(asked)
	}

	// SessionStart moves the terminal to the session Claude runs now.
	tp := filepath.Join(t.TempDir(), "abc.jsonl")
	body, _ := json.Marshal(map[string]any{"hook_event_name": "SessionStart", "session_id": "abc", "transcript_path": tp})
	if _, err := l.HandleHook(context.Background(), id, body); err != nil {
		t.Fatal(err)
	}
	if sess.Info().Claude != "abc" || l.transcriptPath(sess.Info()) != tp {
		t.Fatal("session start not recorded")
	}
}

func TestTranscriptFollow(t *testing.T) {
	var s said
	l, m := newLink(t, &s)
	dir := t.TempDir()
	tp := filepath.Join(dir, "s1.jsonl")
	// An old turn, from before WhatsApp took over: not sent again.
	if err := os.WriteFile(tp, []byte(`{"type":"assistant","message":{"content":[{"type":"text","text":"viejo"}]}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(tp, time.Now().Add(-time.Minute), time.Now().Add(-time.Minute))
	sess, err := m.Create(term.Spec{Kind: "claude", Shell: "cmd", Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	l.transcripts = map[string]string{sess.Info().ID: tp}
	if _, err := l.Attach(sess.Info().ID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(900 * time.Millisecond)
	f, _ := os.OpenFile(tp, os.O_APPEND|os.O_WRONLY, 0o600)
	f.WriteString(`{"type":"assistant","message":{"content":[{"type":"text","text":"nuevo"}]}}` + "\n")
	f.Close()
	waitFor(t, "new reply", 5*time.Second, func() bool { return strings.Contains(s.all(), "nuevo") })
	if strings.Contains(s.all(), "viejo") {
		t.Fatalf("replayed old turn:\n%s", s.all())
	}
}
