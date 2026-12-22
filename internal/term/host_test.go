package term

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestMain also plays the host: the tests run it as a process of its own.
func TestMain(m *testing.M) {
	if c, err := os.UserCacheDir(); err == nil {
		ConsoleDir = filepath.Join(c, "mark-test") // outlives each test's folder
	}
	if os.Getenv("MARK_TEST_ASKER") != "" {
		ServeAsker(os.Stdin, os.Stdout)
		os.Exit(0)
	}
	if dir := os.Getenv("MARK_TEST_HOST"); dir != "" {
		_ = serveHost(context.Background(), dir, slog.New(slog.DiscardHandler), 8*time.Second)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func withHost(t *testing.T, dir string) *Manager {
	t.Helper()
	m := NewManager(dir, "", nil)
	m.Host = func(dir string) error {
		cmd := exec.Command(os.Args[0])
		cmd.Env = append(os.Environ(), "MARK_TEST_HOST="+dir)
		return StartHost(cmd)
	}
	return m
}

// Mark restarts while a command runs: the command goes on, and the new Mark
// has the terminal as it was, with what it printed in between.
func TestTerminalsOutliveMark(t *testing.T) {
	if runtime.GOOS != "windows" || testing.Short() {
		t.Skip("needs Windows")
	}
	for _, sh := range []string{"pwsh", "bash", "cmd"} {
		t.Run(sh, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			m := withHost(t, dir)
			s, err := m.Create(Spec{Shell: sh, Cols: 100, Rows: 30, Color: "blue", Prev: []byte("from before")})
			if err != nil {
				t.Skip(err)
			}
			if _, ok := s.p.(*remotePTY); !ok {
				t.Fatal("not in the host")
			}
			waitFor(t, "prompt", 20*time.Second, func() bool { return s.Info().State == StatePrompt })
			cmd := "sleep 1; echo step-one; sleep 2; echo step-two"
			if sh == "cmd" {
				cmd = "ping -n 2 127.0.0.1 >nul & echo step-one& ping -n 3 127.0.0.1 >nul & echo step-two"
			}
			if err := s.Submit(cmd); err != nil {
				t.Fatal(err)
			}
			time.Sleep(300 * time.Millisecond)
			s.SetTitle("mine")
			id, pid := s.Info().ID, s.p.PID()
			address := filepath.Join(dir, "run", hostFile)
			_ = os.Remove(address)
			m.keepHost()
			if _, err := os.Stat(address); err != nil {
				t.Fatal("Mark does not write it again: ", err)
			}
			m.Detach()
			if err := os.Remove(address); err != nil { // someone cleans the folder: they are found all the same
				t.Fatal(err)
			}
			time.Sleep(1800 * time.Millisecond) // step-one prints with no Mark

			m2 := withHost(t, dir)
			t.Cleanup(m2.CloseAll)
			got := m2.Reattach()
			if len(got) != 1 || got[0].ID != id || got[0].Title != "mine" || got[0].Color != "blue" {
				t.Fatalf("taken up: %+v", got)
			}
			s2 := m2.Get(id)
			if s2.p.PID() != pid || string(s2.Prev()) != "from before" || !s2.View() {
				t.Fatal("not the same terminal")
			}
			if s2.Info().State != StateRunning {
				t.Fatalf("state %q", s2.Info().State)
			}
			waitFor(t, "both steps", 8*time.Second, func() bool {
				out := s2.Screen()
				return strings.Contains(out, "\nstep-one") && strings.Contains(out, "\nstep-two") && s2.Info().State == StatePrompt
			})
			// and it takes orders
			if err := s2.Submit("echo still-here"); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "an order", 8*time.Second, func() bool { return strings.Contains(s2.Screen(), "\nstill-here") })
			if n, _ := m2.Create(Spec{Shell: "cmd", Cols: 80, Rows: 20}); n == nil || n.Info().ID == id {
				t.Fatal("a new terminal needs its own id")
			}
		})
	}
}

// With its last terminal closed, the host ends.
func TestHostEnds(t *testing.T) {
	if runtime.GOOS != "windows" || testing.Short() {
		t.Skip("needs Windows")
	}
	t.Parallel()
	dir := t.TempDir()
	m := withHost(t, dir)
	s, err := m.Create(Spec{Shell: "cmd", Cols: 80, Rows: 20})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "prompt", 20*time.Second, func() bool { return s.Info().State == StatePrompt })
	if err := s.Submit("exit 3"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "exit code", 10*time.Second, func() bool { in := s.Info(); return in.State == StateExited && in.ExitCode == 3 })
	m.CloseAll()
	waitFor(t, "the host to end", 20*time.Second, func() bool {
		_, err := os.Stat(filepath.Join(dir, "run", hostFile))
		return os.IsNotExist(err)
	})
}
