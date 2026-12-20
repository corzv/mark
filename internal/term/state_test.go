package term

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"
)

func TestFrecency(t *testing.T) {
	now := time.Now()
	often := &Dir{Count: 10, Last: now.Add(-48 * time.Hour)} // 10 × 0.5
	lately := &Dir{Count: 3, Last: now.Add(-time.Minute)}    // 3 × 4
	if frecency(lately, now) <= frecency(often, now) {
		t.Fatal("a folder used just now should rank above one used often days ago")
	}
}

func TestEarlierOutputDropsTimings(t *testing.T) {
	out := earlierOutput([]byte("a\x1b]133;C\x07b\x1b]133;D;0\x07c\x1b]133;A\x07"), time.Now())
	if bytes.Contains(out, []byte("133;C")) || bytes.Contains(out, []byte("133;D")) || !bytes.Contains(out, []byte("133;A")) {
		t.Fatalf("%q", out)
	}
	if !bytes.Contains(out, []byte("Sesión anterior")) {
		t.Fatalf("%q", out)
	}
}

func TestEarlierOutputEndsWhereItEnds(t *testing.T) {
	out := earlierOutput([]byte("uno\r\ndos\r\n\r\n\r\n\x1b[22A\x1b[0m"), time.Now())
	if !bytes.HasPrefix(out, []byte("uno\r\ndos\x1b[?25h")) {
		t.Fatalf("%q", out)
	}
}

func TestRestoreAcrossRestarts(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	dir := t.TempDir()
	home, _ := os.UserHomeDir()
	win := os.Getenv("WINDIR")

	m := NewManager(dir, "", nil)
	closing, err := m.Create(Spec{Cwd: home, Cols: 80, Rows: 20})
	if err != nil {
		t.Fatal(err)
	}
	m.Close(closing.Info().ID) // closed on purpose: not restored
	s, err := m.Create(Spec{Cwd: home, Cols: 100, Rows: 30})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "prompt", 20*time.Second, func() bool { return s.Info().State == StatePrompt })
	_ = s.Submit("cd '" + win + "'; echo antes-del-reinicio")
	waitFor(t, "cd", 10*time.Second, func() bool { return strings.EqualFold(s.Info().Cwd, win) })
	waitFor(t, "output", 5*time.Second, func() bool { return strings.Contains(string(s.Tail(1<<16)), "antes-del-reinicio") })
	s.SetShown([]byte("PS> echo antes-del-reinicio\r\nantes-del-reinicio\r\n")) // what the window draws
	m.CloseAll()                                                                // Mark stops

	m2 := NewManager(dir, "", nil)
	defer m2.CloseAll()
	saved := m2.Saved()
	if len(saved) != 1 || !strings.EqualFold(saved[0].Cwd, win) {
		t.Fatalf("saved: %+v", saved)
	}
	if got := m2.startDir(); !strings.EqualFold(got, win) {
		t.Fatalf("start dir %q, want the last folder %q", got, win)
	}
	if ds := m2.Dirs(5); len(ds) == 0 || !strings.EqualFold(ds[0].Path, win) && !strings.EqualFold(ds[0].Path, home) {
		t.Fatalf("dirs: %+v", ds)
	}
	m2.BeginRestore()
	spec := m2.RestoreSpec(saved[0], 100, 30)
	if !bytes.Contains(spec.Prev, []byte("antes-del-reinicio")) {
		t.Fatal("earlier output not restored")
	}
	r, err := m2.Create(spec)
	if err != nil {
		t.Fatal(err)
	}
	m2.FinishRestore(saved)
	waitFor(t, "restored shell", 20*time.Second, func() bool { return r.Info().State == StatePrompt })
	if !strings.EqualFold(r.Info().Cwd, win) {
		t.Fatalf("restored in %q", r.Info().Cwd)
	}
}
