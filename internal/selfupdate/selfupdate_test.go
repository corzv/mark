package selfupdate

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestMain also plays an installed Mark, whose check refuses some configs.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "check" {
		b, _ := os.ReadFile(os.Args[len(os.Args)-1])
		if strings.Contains(string(b), "nonsense") {
			os.Stderr.WriteString("no such shell")
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func install(t *testing.T, config string) *Mark {
	t.Helper()
	home := t.TempDir()
	m := New(home, home, filepath.Join(home, "config.yaml"))
	exe, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(m.bin(), 0o700)
	put(t, m.Exe(), string(exe))
	put(t, m.Config, config)
	return m
}

func put(t *testing.T, path, s string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(s), 0o700); err != nil {
		t.Fatal(err)
	}
}

func get(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const sample = `# who I obey
owner_phone: "5215512345678"

terminal:
  shell: bash   # for new tabs

alerts:
  ntfy_url: https://ntfy.example/private
connections:
  - name: tracker
    headers: {Authorization: Bearer abc}
`

func TestConfig(t *testing.T) {
	m := install(t, sample)
	ctx := context.Background()
	out, err := m.ReadConfig()
	if err != nil || strings.Contains(out, "private") || strings.Contains(out, "abc") || !strings.Contains(out, "shell: bash") {
		t.Fatalf("%v\n%s", err, out)
	}
	set := func(k, v string) {
		t.Helper()
		if err := m.SetConfig(ctx, k, v); err != nil {
			t.Fatal(err)
		}
	}
	set("terminal.shell", "pwsh")
	if got, want := get(t, m.Config), strings.Replace(sample, "shell: bash   #", "shell: pwsh #", 1); got != want {
		t.Fatalf("more than a line changed:\n%s", got)
	}
	set("voice.language", "es")
	set("terminal.start_dir", "~/dev")
	set("alerts.ntfy_url", "")
	got := get(t, m.Config)
	for _, s := range []string{"# who I obey", "language: es", "start_dir: ~/dev", "# for new tabs", "Bearer abc"} {
		if !strings.Contains(got, s) {
			t.Fatalf("no %q in\n%s", s, got)
		}
	}
	if strings.Contains(got, "ntfy_url") {
		t.Fatal("not removed")
	}
	if get(t, m.Config+".previous") != sample {
		t.Fatal("the previous one is what Mark runs with, not the last edit")
	}
	for _, bad := range [][2]string{{"terminal.shell", "nonsense"}, {"terminal.shell.x", "1"}, {"terminal.shell", "[a"}, {"", "x"}, {"nope.x", ""}, {"connections", "[{token: (hidden)}]"}} {
		if m.SetConfig(ctx, bad[0], bad[1]) == nil {
			t.Errorf("accepted %v", bad)
		}
		if get(t, m.Config) != got {
			t.Fatalf("%v changed the config", bad)
		}
	}
	for k, want := range map[string]bool{"terminal.shell": false, "Owner_phone": true, "permissions.rules": true, "guard": true, "claude.model": true, "chat.idle_timeout": false} {
		if Sensitive(k) != want {
			t.Errorf("Sensitive(%s) = %v", k, !want)
		}
	}
}

// world is a machine where Marks start and die.
type world struct {
	mu    sync.Mutex
	pid   int // the Mark running, 0 for none
	next  int
	start func(w *world) int
}

func (w *world) life() Life {
	return Life{
		Alive: func(pid int) bool { w.mu.Lock(); defer w.mu.Unlock(); return pid != 0 && w.pid == pid },
		Healthy: func() (int, bool) {
			w.mu.Lock()
			defer w.mu.Unlock()
			return w.pid, w.pid != 0
		},
		Start: func() {
			w.mu.Lock()
			defer w.mu.Unlock()
			if w.pid == 0 {
				w.pid = w.start(w)
			}
		},
		Kill:     func(int) { w.mu.Lock(); w.pid = 0; w.mu.Unlock() },
		Patience: 1200 * time.Millisecond, Settle: 300 * time.Millisecond,
	}
}

func TestWatch(t *testing.T) {
	for _, c := range []struct {
		name  string
		works func(exe string) bool
		phase string
		exe   string
	}{
		{"works", func(string) bool { return true }, Done, "new"},
		{"does not start", func(exe string) bool { return exe == "old" }, RolledBack, "old"},
		{"nothing starts", func(string) bool { return false }, Failed, "old"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m := install(t, sample)
			markw := m.Binaries()[1]
			for _, p := range m.Binaries() {
				put(t, p, "old")
				put(t, next(p), "new")
			}
			replaced, err := m.Swap()
			if err != nil || get(t, m.Exe()) != "new" || get(t, markw+".previous") != "old" {
				t.Fatal(replaced, err)
			}
			if err := m.Begin("update", 7, replaced, &Resume{Origin: "whatsapp", Text: "go on"}); err != nil {
				t.Fatal(err)
			}
			w := &world{pid: 7, next: 8, start: func(w *world) int {
				if !c.works(get(t, m.Exe())) {
					return 0
				}
				w.next++
				return w.next
			}}
			time.AfterFunc(150*time.Millisecond, func() { w.mu.Lock(); w.pid = 0; w.mu.Unlock() })
			st := m.Watch(w.life())
			if st.Phase != c.phase || get(t, m.Exe()) != c.exe || get(t, markw) != c.exe {
				t.Fatalf("%+v, runs %s", st, get(t, m.Exe()))
			}
			got, ok := m.TakeResume(context.Background())
			if !ok || got.Phase != c.phase || got.Resume.Text != "go on" {
				t.Fatalf("resume %+v %v", got, ok)
			}
			if _, again := m.TakeResume(context.Background()); again {
				t.Fatal("resumed twice")
			}
		})
	}
}

// One that answers and then dies is not a good one.
func TestWatchSettles(t *testing.T) {
	m := install(t, sample)
	for _, p := range m.Binaries() {
		put(t, p, "old")
		put(t, next(p), "new")
	}
	replaced, err := m.Swap()
	if err != nil {
		t.Fatal(err)
	}
	_ = m.Begin("update", 0, replaced, nil)
	w := &world{next: 1}
	w.start = func(w *world) int {
		w.next++
		if get(t, m.Exe()) == "new" {
			time.AfterFunc(100*time.Millisecond, func() { w.mu.Lock(); w.pid = 0; w.mu.Unlock() })
		}
		return w.next
	}
	if st := m.Watch(w.life()); st.Phase != RolledBack || get(t, m.Exe()) != "old" || w.pid == 0 {
		t.Fatalf("%+v", st)
	}
}

func TestSourceAndCopy(t *testing.T) {
	m := install(t, sample)
	if _, err := m.Source(); err == nil {
		t.Fatal("no source recorded")
	}
	src := t.TempDir()
	put(t, filepath.Join(m.Home, "source"), src)
	if _, err := m.Source(); err == nil {
		t.Fatal("not Mark's")
	}
	put(t, filepath.Join(src, "go.mod"), "module mark\n")
	if got, err := m.Source(); err != nil || got != src {
		t.Fatal(got, err)
	}
	a, err := Copy(m.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := Copy(m.DataDir); err != nil || b != a || Version(a) != Version(os.Args[0]) {
		t.Fatal(b, err)
	}
}

// The whole of an update but its restart, on a source as small as can be.
func TestBuild(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles")
	}
	m := install(t, sample)
	src := t.TempDir()
	put(t, filepath.Join(m.Home, "source"), src)
	for _, d := range []string{"cmd/mark", "cmd/markw", "internal/ui/assets"} {
		_ = os.MkdirAll(filepath.Join(src, d), 0o700)
	}
	put(t, filepath.Join(src, "go.mod"), "module mark\n\ngo 1.24\n")
	put(t, filepath.Join(src, "internal/ui/assets/term.js"), "")
	put(t, filepath.Join(src, "cmd/markw/main.go"), "package main\n\nfunc main() {}\n")
	main := filepath.Join(src, "cmd/mark/main.go")
	build := func(body string) error {
		put(t, main, "package main\n\nimport \"os\"\n\nfunc main() { "+body+" }\n")
		return m.Build(context.Background(), true, func(string) {})
	}
	old := get(t, m.Exe())
	if err := build("undefined"); err == nil || !strings.Contains(err.Error(), "main.go") {
		t.Fatal(err)
	}
	if err := build(`println("no config"); os.Exit(1)`); err == nil || !strings.Contains(err.Error(), "no config") {
		t.Fatal(err)
	}
	if get(t, m.Exe()) != old {
		t.Fatal("a bad build got in")
	}
	put(t, m.Binaries()[1], "old window")
	if err := build("os.Exit(0)"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Swap(); err != nil || get(t, m.Exe()) == old {
		t.Fatal("not in place", err)
	}
}
