package term

import (
	"bytes"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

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

func TestScanOSC(t *testing.T) {
	s := &Session{in: Info{Kind: "shell"}}
	ev := s.scanOSC([]byte("x\x1b]7;file://localhost/C%3A/Users/a%20b\x07\x1b]133;"))
	if len(ev) != 1 || s.in.Cwd != `C:\Users\a b` {
		t.Fatalf("cwd: %v %q", ev, s.in.Cwd)
	}
	ev = s.scanOSC([]byte("A\x07prompt> "))
	if len(ev) != 1 || s.in.State != StatePrompt {
		t.Fatalf("split OSC 133: %v %q", ev, s.in.State)
	}
	s.scanOSC([]byte("\x1b]9;9;D:\\work\x1b\\"))
	if s.in.Cwd != `D:\work` {
		t.Fatalf("osc 9;9: %q", s.in.Cwd)
	}
}

func TestDedupeEnv(t *testing.T) {
	got := dedupeEnv([]string{"Path=a", "X=1", "PATH=b", "bad"})
	if strings.Join(got, ",") != "PATH=b,X=1" {
		t.Fatal(got)
	}
}

func TestRealShell(t *testing.T) {
	if runtime.GOOS != "windows" || testing.Short() {
		t.Skip("needs Windows")
	}
	m := NewManager(t.TempDir(), "", nil)
	defer m.CloseAll()
	home, _ := os.UserHomeDir()
	s, err := m.Create(Spec{Cwd: home, Cols: 100, Rows: 30})
	if err != nil {
		t.Fatal(err)
	}
	_, ch, cancel := s.Subscribe()
	defer cancel()
	var out bytes.Buffer
	go func() {
		for msg := range ch {
			out.Write(msg.Data)
		}
	}()
	waitFor(t, "first prompt", 20*time.Second, func() bool { return s.Info().State == StatePrompt })
	win := os.Getenv("WINDIR")
	if err := s.Submit("cd '" + win + "'; echo mark-ok"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "cwd change", 10*time.Second, func() bool { return strings.EqualFold(s.Info().Cwd, win) })
	waitFor(t, "echo output", 5*time.Second, func() bool { return strings.Contains(string(s.Tail(1<<16)), "mark-ok") })
	if scr := s.Screen(); !strings.Contains(scr, "mark-ok") {
		t.Fatalf("screen copy misses the output:\n%s", scr)
	}
	if err := s.Resize(80, 20); err != nil {
		t.Fatal(err)
	}
	pid := s.Info()
	_ = pid
	if !m.Close(s.Info().ID) {
		t.Fatal("close")
	}
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("not closed")
	}
}
