// Package selfupdate lets Mark change itself while it runs: build a new version
// from its source and put it in place, change its config, and restart. The
// terminals are not touched: they live in a process of their own (package term).
//
// Nothing that fails reaches the running Mark: a build must compile, pass its
// tests and start (`mark check`) before it is swapped in. After the restart a
// watcher, a process apart, waits for the new Mark to answer; if it does not,
// it puts back what there was and starts that.
package selfupdate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Phases of a change.
const (
	Restarting = "restarting"  // Mark is about to go, or gone
	Done       = "done"        // the new one answers
	RolledBack = "rolled back" // it did not; what there was is back
	Failed     = "failed"      // neither starts
)

// Resume is what Mark goes on with after a restart it asked for itself.
type Resume struct {
	Origin string `json:"origin,omitempty"` // where the task came from
	Text   string `json:"text,omitempty"`   // what is left to do
}

// State is the last change (run/update.json): the new Mark, the watcher and
// `mark update` read each other through it.
type State struct {
	Phase   string    `json:"phase"`
	What    string    `json:"what"` // restart | update | config
	OldPID  int       `json:"oldPid"`
	Files   []string  `json:"files,omitempty"` // replaced; each has its .previous beside it
	Version string    `json:"version,omitempty"`
	Resume  *Resume   `json:"resume,omitempty"`
	Error   string    `json:"error,omitempty"`
	At      time.Time `json:"at"`
}

// Mark is an installed Mark.
type Mark struct {
	Home    string // ~/.mark: bin, source, stop
	DataDir string
	Config  string // the config file
	mu      sync.Mutex
	pending map[string]bool // replaced and not running yet: their .previous is what runs
}

// New is the Mark installed in home.
func New(home, dataDir, config string) *Mark {
	return &Mark{Home: home, DataDir: dataDir, Config: config, pending: map[string]bool{}}
}

func (m *Mark) bin() string       { return filepath.Join(m.Home, "bin") }
func (m *Mark) statePath() string { return filepath.Join(m.DataDir, "run", "update.json") }

func exeName(n string) string {
	if runtime.GOOS == "windows" {
		return n + ".exe"
	}
	return n
}

// next is where the build of an executable waits: still one by its name, as
// Windows only runs those.
func next(exe string) string {
	return filepath.Join(filepath.Dir(exe), exeName(strings.TrimSuffix(filepath.Base(exe), ".exe")+".new"))
}

// Exe is the installed Mark.
func (m *Mark) Exe() string { return filepath.Join(m.bin(), exeName("mark")) }

// Binaries are the files an update replaces.
func (m *Mark) Binaries() []string {
	return []string{m.Exe(), filepath.Join(m.bin(), exeName("markw"))}
}

// ReadState is the last change made to Mark.
func (m *Mark) ReadState() (State, bool) {
	var st State
	b, err := os.ReadFile(m.statePath())
	return st, err == nil && json.Unmarshal(b, &st) == nil
}

func (m *Mark) writeState(st State) error {
	st.At = time.Now()
	b, _ := json.MarshalIndent(st, "", "  ")
	return writeFile(m.statePath(), b)
}

func writeFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// TakeResume is what the previous Mark left to go on with, once. It waits for
// the watcher's word on how the change went.
func (m *Mark) TakeResume(ctx context.Context) (State, bool) {
	st, ok := m.ReadState()
	for ok && st.Resume != nil && st.Phase == Restarting && time.Since(st.At) < 3*time.Minute {
		select {
		case <-ctx.Done():
			return st, false
		case <-time.After(250 * time.Millisecond):
		}
		st, ok = m.ReadState()
	}
	if !ok || st.Resume == nil || time.Since(st.At) > 15*time.Minute {
		return st, false
	}
	left := st
	left.Resume = nil
	return st, m.writeState(left) == nil
}

// Source is the folder Mark is built from: the one it was installed from.
func (m *Mark) Source() (string, error) {
	b, err := os.ReadFile(filepath.Join(m.Home, "source"))
	if err != nil {
		return "", errors.New("Mark does not know where its source is: run scripts/install.ps1 once from the repository")
	}
	dir := strings.TrimSpace(strings.TrimPrefix(string(b), "\ufeff"))
	mod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil || !bytes.HasPrefix(mod, []byte("module mark")) {
		return "", fmt.Errorf("%s is not Mark's source", dir)
	}
	return dir, nil
}

// Changes says what an update would install: the commit and what is not committed.
func (m *Mark) Changes() string {
	dir, err := m.Source()
	if err != nil {
		return err.Error()
	}
	git := func(args ...string) string {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		hide(cmd)
		out, _ := cmd.Output()
		return strings.TrimRight(string(out), "\r\n ")
	}
	s := git("log", "-1", "--format=%h %s")
	if files := git("status", "--porcelain"); files != "" {
		lines := strings.Split(files, "\n")
		s += fmt.Sprintf("\n+ %d files not committed:", len(lines))
		for i, l := range lines {
			if i == 12 {
				s += "\n…"
				break
			}
			s += "\n" + strings.TrimSpace(l)
		}
	}
	return s
}

// Build compiles Mark from its source next to the installed one, having vetted
// and tested it, and checks that the result starts. say tells how it goes.
func (m *Mark) Build(ctx context.Context, tests bool, say func(string)) error {
	src, err := m.Source()
	if err != nil {
		return err
	}
	run := func(dir, name string, args ...string) error {
		say(name + " " + strings.Join(args, " "))
		out, err := output(ctx, dir, name, args...)
		if err != nil {
			return fmt.Errorf("%s %s: %w\n%s", name, strings.Join(args, " "), err, tail(out, 6000))
		}
		return nil
	}
	if web := filepath.Join(src, "web"); staleWeb(src) {
		if _, err := os.Stat(filepath.Join(web, "node_modules")); err != nil {
			return errors.New("web/src changed and its page is not built: run npm ci in web/ first")
		}
		if err := run(web, npm(), "run", "build"); err != nil {
			return err
		}
	}
	bins := m.Binaries()
	mark, markw := next(bins[0]), next(bins[1])
	if err := run(src, "go", "build", "-o", mark, "./cmd/mark"); err != nil {
		return err
	}
	args := []string{"build"}
	if runtime.GOOS == "windows" {
		args = append(args, "-ldflags", "-H=windowsgui")
	}
	if err := run(src, "go", append(args, "-o", markw, "./cmd/markw")...); err != nil {
		return err
	}
	if tests {
		if err := run(src, "go", "vet", "./..."); err != nil {
			return err
		}
		if err := run(src, "go", "test", "-short", "./..."); err != nil {
			return err
		}
	}
	return m.check(ctx, mark, m.Config)
}

// check runs a Mark's own check: it reads its config and what it needs to start.
func (m *Mark) check(ctx context.Context, exe, config string) error {
	args := []string{"check"}
	if config != "" {
		args = append(args, "-config", config)
	}
	if out, err := output(ctx, m.DataDir, exe, args...); err != nil {
		return fmt.Errorf("the new Mark would not start: %w\n%s", err, tail(out, 3000))
	}
	return nil
}

// Swap puts the build in place. The one running goes on: its file only gets
// another name.
func (m *Mark) Swap() ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var done []string
	for _, p := range m.Binaries() {
		if err := m.replace(p, next(p)); err != nil {
			for _, d := range done {
				_ = restore(d)
				delete(m.pending, d)
			}
			return nil, err
		}
		done = append(done, p)
	}
	if src, err := m.Source(); err == nil {
		for _, n := range []string{"start-mark.ps1", "stop-mark.ps1"} {
			if b, err := os.ReadFile(filepath.Join(src, "scripts", n)); err == nil {
				_ = os.WriteFile(filepath.Join(m.bin(), n), b, 0o644)
			}
		}
	}
	return done, nil
}

// replace puts next at path, keeping what was there as path.previous. Changed
// twice before a restart, .previous is still what the running Mark started with.
func (m *Mark) replace(path, next string) error {
	if _, err := os.Stat(next); err != nil {
		return err
	}
	if m.pending[path] {
		if err := putAway(path); err != nil {
			return err
		}
		return os.Rename(next, path)
	}
	if err := putAway(path + ".previous"); err != nil {
		return err
	}
	if err := os.Rename(path, path+".previous"); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.Rename(next, path); err != nil {
		_ = os.Rename(path+".previous", path)
		return err
	}
	m.pending[path] = true
	return nil
}

// restore puts path.previous back.
func restore(path string) error {
	if _, err := os.Stat(path + ".previous"); err != nil {
		return err
	}
	if err := putAway(path); err != nil {
		return err
	}
	return os.Rename(path+".previous", path)
}

// putAway frees a name. An executable that is running can't be deleted, but it
// can be renamed; those are deleted when nothing runs them any more.
func putAway(path string) error {
	old, _ := filepath.Glob(path + ".old-*")
	for _, p := range old {
		_ = os.Remove(p)
	}
	err := os.Remove(path)
	if err == nil || os.IsNotExist(err) {
		return nil
	}
	return os.Rename(path, fmt.Sprintf("%s.old-%d", path, time.Now().UnixNano()))
}

// Version names an executable by its contents.
func Version(exe string) string {
	f, err := os.Open(exe)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// Copy is a copy of this executable, for a process that must outlive Mark: an
// update can then replace Mark's own file, and stopping Mark leaves it alone.
func Copy(dataDir string) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(dataDir, "run", "host")
	if filepath.Dir(exe) == dir {
		return exe, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, exeName("mark-host-"+Version(exe)))
	if a, err := os.Stat(path); err == nil {
		if b, err := os.Stat(exe); err == nil && a.Size() == b.Size() {
			return path, nil
		}
	}
	others, _ := filepath.Glob(filepath.Join(dir, "mark-host-*"))
	for _, p := range others {
		_ = os.Remove(p) // fails, rightly, while it runs
	}
	in, err := os.Open(exe)
	if err != nil {
		return "", err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(dir, "copy-*")
	if err != nil {
		return "", err
	}
	_, err = io.Copy(tmp, in)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), 0o700)
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		if _, serr := os.Stat(path); serr == nil {
			return path, nil // another Mark just made it
		}
		return "", err
	}
	return path, nil
}

// Life is how the watcher sees and handles Mark's process.
type Life struct {
	Alive   func(pid int) bool
	Healthy func() (pid int, ok bool) // the Mark that answers
	Start   func()
	Kill    func(pid int)
	// Patience is how long a Mark has to start answering, and Settle how long it
	// must go on doing so.
	Patience, Settle time.Duration
}

// Begin records a change that needs a restart; the watcher and the next Mark
// take it from there.
func (m *Mark) Begin(what string, pid int, files []string, r *Resume) error {
	return m.writeState(State{Phase: Restarting, What: what, OldPID: pid, Files: files, Version: Version(m.Exe()), Resume: r})
}

// Watch sees a change through: the old Mark leaves, a new one answers and goes
// on answering, or what there was comes back.
func (m *Mark) Watch(l Life) State {
	st, _ := m.ReadState()
	finish := func(phase, why string) State {
		if now, ok := m.ReadState(); ok {
			st.Resume = now.Resume // taken meanwhile, perhaps
		}
		st.Phase, st.Error = phase, why
		if err := m.writeState(st); err != nil {
			st.Error += " " + err.Error()
		}
		return st
	}
	wait := func(d time.Duration, ok func() bool) bool {
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if ok() {
				return true
			}
		}
		return ok()
	}
	leave := func(pid int) {
		if pid != 0 && !wait(20*time.Second, func() bool { return !l.Alive(pid) }) {
			l.Kill(pid)
			wait(5*time.Second, func() bool { return !l.Alive(pid) })
		}
	}
	up := func() error {
		var pid int
		healthy := func() bool {
			p, ok := l.Healthy()
			if ok && p != st.OldPID {
				pid = p
				return true
			}
			return false
		}
		if !wait(l.Patience/4, healthy) { // its supervisor starts it; without one, this does
			l.Start()
			if !wait(l.Patience*3/4, healthy) {
				return errors.New("the new Mark did not start")
			}
		}
		if wait(l.Settle, func() bool { return !l.Alive(pid) }) {
			return errors.New("the new Mark started and then stopped")
		}
		return nil
	}
	leave(st.OldPID)
	err := up()
	if err == nil {
		return finish(Done, "")
	}
	if len(st.Files) == 0 {
		return finish(Failed, err.Error())
	}
	why := err.Error()
	for _, f := range st.Files {
		if err := restore(f); err != nil {
			why += "; " + err.Error()
		}
	}
	// Said before the old one starts: it is the one to tell it.
	st = finish(RolledBack, why)
	if pid, ok := l.Healthy(); ok {
		l.Kill(pid)
		st.OldPID = pid
	}
	if err := up(); err != nil {
		return finish(Failed, why+"; and the previous one: "+err.Error())
	}
	return finish(RolledBack, why)
}

func npm() string {
	if runtime.GOOS == "windows" {
		return "npm.cmd"
	}
	return "npm"
}

// staleWeb reports whether the page's source is newer than what is built.
func staleWeb(src string) bool {
	built, err := os.Stat(filepath.Join(src, "internal", "ui", "assets", "term.js"))
	if err != nil {
		return true
	}
	files, _ := filepath.Glob(filepath.Join(src, "web", "src", "*"))
	for _, f := range files {
		if st, err := os.Stat(f); err == nil && st.ModTime().After(built.ModTime()) {
			return true
		}
	}
	return false
}

func output(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	hide(cmd)
	return cmd.CombinedOutput()
}

func tail(b []byte, n int) string {
	s := strings.TrimSpace(string(b))
	if len(s) > n {
		s = "…" + s[len(s)-n:]
	}
	return s
}
