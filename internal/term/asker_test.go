package term

import (
	"bytes"
	"os"
	"os/exec"
	"runtime"
	"testing"
	"time"
)

// A program that waits for keys is told apart from one that takes its time, in
// every shell: the keyboard goes to the first, never to the second.
func TestReading(t *testing.T) {
	if runtime.GOOS != "windows" || testing.Short() {
		t.Skip("needs a real console")
	}
	for shell, cmds := range map[string][2][]string{
		"pwsh": {{"Start-Sleep 2", "ping -n 3 127.0.0.1", `node -e "setTimeout(()=>{},2000)"`}, {"Read-Host name", "cmd /c pause", `node -e "process.stdin.setRawMode(true);process.stdin.on('data',()=>process.exit())"`}},
		"cmd":  {{"ping -n 3 127.0.0.1 >nul", `node -e "setTimeout(()=>{},2000)"`}, {"pause", "set /p x=name:"}},
		"bash": {{"sleep 2", "ping -n 3 127.0.0.1"}, {"read -p 'name: ' x", `node -e "process.stdin.setRawMode(true);process.stdin.on('data',()=>process.exit())"`}},
	} {
		t.Run(shell, func(t *testing.T) {
			t.Parallel()
			if _, err := exec.LookPath(shell); err != nil {
				t.Skip(err)
			}
			m := NewManager(t.TempDir(), shell, nil)
			m.Asker = func() *exec.Cmd {
				c := exec.Command(os.Args[0])
				c.Env = append(os.Environ(), "MARK_TEST_ASKER=1")
				return c
			}
			defer m.CloseAll()
			s, err := m.Create(Spec{Cwd: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			// In place of the window: it answers where the cursor is.
			_, ch, stop := s.Subscribe()
			defer stop()
			go func() {
				for m := range ch {
					if len(m.Data) > 0 && bytes.Contains(m.Data, []byte(askCursor)) {
						_, _ = s.Write([]byte("\x1b[1;1R"))
					}
				}
			}()
			prompt := func(n int) {
				t.Helper()
				for end := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
					if in := s.Info(); in.State == StatePrompt && in.Prompts >= n {
						return
					}
					if time.Now().After(end) {
						t.Fatalf("no prompt: %+v\n%s", s.Info(), s.Screen())
					}
				}
			}
			prompt(1)
			for _, cmd := range cmds[0] {
				n := s.Info().Prompts
				_ = s.Submit(cmd)
				for s.Info().Prompts == n {
					if s.Info().Reading {
						t.Fatalf("%s: it does not wait for keys\n%s", cmd, s.Screen())
					}
					time.Sleep(5 * time.Millisecond)
				}
			}
			for _, cmd := range cmds[1] {
				prompt(1)
				n, since := s.Info().Prompts, time.Now()
				_ = s.Submit(cmd)
				for !s.Info().Reading {
					if time.Since(since) > 10*time.Second {
						t.Fatalf("%s: it waits for keys\n%+v\n%s", cmd, s.Info(), s.Screen())
					}
					time.Sleep(5 * time.Millisecond)
				}
				t.Logf("%s: seen after %v", cmd, time.Since(since).Round(time.Millisecond))
				_, _ = s.Write([]byte("x\r"))
				prompt(n + 1)
				if s.Info().Reading {
					t.Fatal("back at the prompt nothing reads")
				}
			}
		})
	}
}
