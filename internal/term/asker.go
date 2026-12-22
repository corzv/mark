package term

import (
	"bufio"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Whether a program waits for keys, or is only taking its time, decides who
// gets the keyboard: the program, or the window's input, where the next command
// is being typed. The console knows. Asking it means attaching to it for a few
// milliseconds, and a process is attached to one console at a time and gets its
// Ctrl+C, so a small process of its own does it (`mark asker`). If it dies,
// nothing is lost and the next question starts another.

// Asker makes the command of that process.
type Asker func() *exec.Cmd

type asker struct {
	mu    sync.Mutex
	cmd   *exec.Cmd
	in    io.WriteCloser
	out   chan string
	fails int
	quiet time.Time // no questions until then
	last  time.Time // when it was last on a console
}

// hush keeps the asker off the consoles for a moment. Windows gives a Ctrl+C to
// the processes of a console one by one, and stops at one that is just leaving:
// what you wanted to stop would not hear of it.
func (a *asker) hush() {
	a.mu.Lock()
	time.Sleep(time.Until(a.last.Add(40 * time.Millisecond))) // Windows takes a moment to see it gone
	a.quiet = time.Now().Add(250 * time.Millisecond)
	a.mu.Unlock()
}

// ask says whether something reads the keyboard in the console of process pid.
// known is false when nobody can tell.
func (a *asker) ask(start Asker, pid int) (reading, known bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	time.Sleep(time.Until(a.quiet))
	if start == nil || a.fails > 5 {
		return false, false
	}
	if a.cmd == nil && a.open(start) != nil {
		a.fails++
		return false, false
	}
	defer func() { a.last = time.Now() }()
	if _, err := fmt.Fprintln(a.in, pid); err != nil {
		a.shut()
		return false, false
	}
	select {
	case l, ok := <-a.out:
		if !ok { // a Ctrl+C reached it; the next question starts another
			a.shut()
			return false, false
		}
		a.fails = 0
		return l == "1", l == "1" || l == "0"
	case <-time.After(2 * time.Second):
		a.fails++
		a.shut()
		return false, false
	}
}

func (a *asker) open(start Asker) error {
	cmd := start()
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	apartFromConsole(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	lines := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
		_ = cmd.Wait()
	}()
	a.cmd, a.in, a.out = cmd, in, lines
	return nil
}

func (a *asker) shut() {
	if a.cmd == nil {
		return
	}
	a.in.Close()
	_ = a.cmd.Process.Kill()
	a.cmd = nil
}

// ServeAsker answers questions until in closes: a process id on each line; back
// comes 1 (something reads the keyboard), 0 (nothing does) or ? (no telling).
func ServeAsker(in io.Reader, out io.Writer) {
	sc := bufio.NewScanner(in)
	for sc.Scan() {
		ans := "?"
		if pid, err := strconv.Atoi(strings.TrimSpace(sc.Text())); err == nil && pid > 0 {
			if r, ok := consoleReads(pid); ok {
				ans = "0"
				if r {
					ans = "1"
				}
			}
		}
		if _, err := fmt.Fprintln(out, ans); err != nil {
			return
		}
	}
}

// question is a line that stops where an answer goes: "Name: ", "Go on? [y/N] ".
var question = regexp.MustCompile(`[:?>\])]\s*$`)

// watch follows a terminal that is not at its prompt until a program is found
// waiting for keys, which the window hears of (Info.Reading). From then on it
// has the keyboard until the prompt is back.
func (s *Session) watch(run int) {
	since := time.Now()
	yes := 0
	for {
		pause := 40 * time.Millisecond
		switch d := time.Since(since); {
		case d > 30*time.Second:
			pause = 300 * time.Millisecond
		case d > 3*time.Second:
			pause = 120 * time.Millisecond
		}
		select {
		case <-s.done:
			return
		case <-time.After(pause):
		}
		s.mu.Lock()
		if s.closed || s.runs != run || s.in.State == StatePrompt || s.in.State == StateExited || s.in.Reading {
			s.mu.Unlock()
			return
		}
		if len(s.held) > 0 { // the Enter that starts it has not left yet
			since, yes = time.Now(), 0
			s.mu.Unlock()
			continue
		}
		// Until the command starts it is the shell who reads: the line it was
		// sent, or, if it never starts, the rest of it (an open brace).
		wait := 450 * time.Millisecond
		if s.in.Shell == "cmd" && s.in.State == StateRunning {
			wait = 80 * time.Millisecond // it does not say when a command starts
		}
		if !s.began && time.Since(since) < wait {
			s.mu.Unlock()
			continue
		}
		asks := time.Since(s.in.LastOutput) > 250*time.Millisecond && question.MatchString(s.screen.line())
		bash := s.in.Shell == "bash"
		s.mu.Unlock()

		reading, known := s.m.ask.ask(s.m.Asker, s.p.PID())
		// Git Bash reads the keyboard in its own way: a question on the screen counts too.
		if reading || (asks && (bash || !known)) {
			yes++
		} else {
			yes = 0
		}
		// Three times in a row: right after a command the shell reads again, and its
		// prompt may still be on its way here.
		if yes < 3 {
			continue
		}
		s.mu.Lock()
		ok := s.runs == run && (s.in.State == StateRunning || s.in.State == StateUnknown)
		if ok {
			s.in.Reading = true
		}
		s.mu.Unlock()
		if ok {
			s.emit("reading")
		}
		return
	}
}

// away notes that the terminal is no longer at its prompt. Callers hold s.mu.
func (s *Session) away() {
	s.runs++
	s.in.Reading, s.began = false, false
	if s.in.Kind != "claude" && !s.replayed {
		go s.watch(s.runs)
	}
}
