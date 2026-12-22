package term

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestModesFollowTheOutput(t *testing.T) {
	var m modes
	m.feed([]byte("x\x1b[?2004h\x1b[?1;1006h\x1b[?25l\x1b[>1u\x1b[?20"))
	m.feed([]byte("26h\x1b[?1049h\x1b[31m\x1b[?1l\x1b"))
	m.feed([]byte("[?25h"))
	if !m.on(2004) || !m.on(1006) || m.on(1) || !m.on(25) || m.on(2026) {
		t.Fatalf("%+v", m)
	}
	if got, want := string(m.sequence()), "\x1b[?1049h\x1b[?1006h\x1b[?2004h\x1b[>1u"; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	m.feed([]byte("\x1b[<u\x1bc"))
	if got := m.sequence(); len(got) != 0 {
		t.Fatalf("after a reset: %q", got)
	}
}

func TestLateViewerGetsTheModes(t *testing.T) {
	s := &Session{m: NewManager("", "", nil), subs: map[chan Msg]struct{}{}}
	s.in.Cols, s.in.Rows = 80, 24
	s.screen = newMirror(80, 24)
	s.output([]byte("\x1b[?2004h\x1b[?1000h\r\n"))
	line := []byte(strings.Repeat("a", 78) + "\r\n")
	for n := 0; n < backlogSize+4096; n += len(line) {
		s.output(line)
	}
	got, _, cancel := s.Subscribe()
	defer cancel()
	if !strings.HasPrefix(string(got), "\x1b[?1000h\x1b[?2004haaa") {
		t.Fatalf("%q", got[:40])
	}
}

// Mark's own console passes on what programs ask of the terminal.
func TestOwnConsolePassesSequences(t *testing.T) {
	if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" || testing.Short() {
		t.Skip("needs Windows x64")
	}
	m := NewManager(t.TempDir(), "", nil)
	defer m.CloseAll()
	s, err := m.Create(Spec{Argv: []string{"powershell", "-NoProfile", "-Command", "$e=[char]27; [Console]::Write(\"${e}[?2004h${e}]9;4;1;40${e}\\seen\"); Start-Sleep 5"}, Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the text", 15*time.Second, func() bool { return strings.Contains(string(s.Tail(1<<16)), "seen") })
	out := string(s.Tail(1 << 16))
	for _, want := range []string{"\x1b[?2004h", "\x1b]9;4;1;40"} {
		if !strings.Contains(out, want) {
			t.Errorf("lost %q in %q", want, out)
		}
	}
}

func TestBashSaysWhatItDoes(t *testing.T) {
	if _, err := shellPath("bash"); err != nil || testing.Short() {
		t.Skip("needs Git Bash")
	}
	m := NewManager(t.TempDir(), "bash", nil)
	defer m.CloseAll()
	dir := filepath.Join(t.TempDir(), "con ñ 50%")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	s, err := m.Create(Spec{Cwd: dir, Cols: 100, Rows: 30})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "first prompt", 20*time.Second, func() bool { return s.Info().State == StatePrompt })
	if got := s.Info().Cwd; !strings.EqualFold(got, dir) {
		t.Errorf("folder %q, want %q", got, dir)
	}
	if err := s.Submit("sleep 1; false"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "running", 5*time.Second, func() bool { return strings.Contains(string(s.Tail(1<<16)), "\x1b]133;C") })
	waitFor(t, "its exit code", 10*time.Second, func() bool { return strings.Contains(string(s.Tail(1<<16)), "\x1b]133;D;1") })
	waitFor(t, "the prompt again", 5*time.Second, func() bool { return s.Info().State == StatePrompt })
}

// What programs ask of the terminal must not move or color Mark's own copy of
// the screen, which WhatsApp shows.
func TestScreenIgnoresWhatItDoesNotKnow(t *testing.T) {
	s := &Session{m: NewManager("", "", nil), subs: map[chan Msg]struct{}{}}
	s.in.Cols, s.in.Rows = 40, 6
	s.screen = newMirror(40, 6)
	out := []byte("one\r\ntwo\x1b[>1u\x1b[?u\x1b[>4;2m\x1b[>0q\x1b[?2026h\x1b]9;4;1;40\x07\x1b]52;c;aG9sYQ==\x07\x1b]777;notify;a;b\x07\x1bP+q544e\x1b\\ three\x1b[<u\x1b[?2026l\x1b[=0;1u four\x1b[>4m five")
	for i := range out { // cut anywhere, as reads are
		s.output(out[i : i+1])
	}
	got := strings.TrimSpace(s.Screen())
	if want := "one\ntwo three four five"; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

// With no window to say where the cursor is, the console must not stall, nor
// mix up what is typed before the prompt comes back.
func TestTypeAheadWithNoWindow(t *testing.T) {
	if runtime.GOOS != "windows" || testing.Short() {
		t.Skip("needs Windows")
	}
	for _, sh := range []string{"pwsh", "bash"} {
		t.Run(sh, func(t *testing.T) {
			t.Parallel()
			m := NewManager(t.TempDir(), "", nil)
			t.Cleanup(m.CloseAll)
			s, err := m.Create(Spec{Shell: sh, Cols: 100, Rows: 30})
			if err != nil {
				t.Skip(err)
			}
			prompt := func() bool { return s.Info().State == StatePrompt }
			waitFor(t, "prompt", 20*time.Second, prompt)
			for range 8 {
				if err := s.Submit("sleep 0.4"); err != nil {
					t.Fatal(err)
				}
				time.Sleep(60 * time.Millisecond)
				for _, c := range "echo ty-ahead-w" {
					_, _ = s.Write([]byte(string(c)))
					time.Sleep(25 * time.Millisecond)
				}
				last := ""
				waitFor(t, "what was typed", 5*time.Second, func() bool {
					lines := strings.Split(s.Screen(), "\n")
					last = lines[len(lines)-1]
					return len(last) >= 15 && strings.HasSuffix(last, "w") || strings.HasPrefix(last, "echo ty-ahead-w")
				})
				if last != "echo ty-ahead-w" {
					t.Fatalf("got %q", last)
				}
				_, _ = s.Write([]byte("\x03"))
				time.Sleep(250 * time.Millisecond)
			}
		})
	}
}
