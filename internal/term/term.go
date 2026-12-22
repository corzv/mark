// Package term runs Mark's terminals: shells and Claude Code sessions on Windows
// pseudo consoles, which the window draws (xterm.js over a websocket) and Mark
// itself can type into, so a session started at the desk can go on from WhatsApp.
//
// A terminal lives while its tab is open: closing the tab, or Mark's window,
// kills it and everything it started. Restarting Mark does not: the consoles
// live in a process of their own (host.go) and Mark takes them up again.
package term

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hinshun/vt10x"
)

// pty is a process on a pseudo console.
type pty interface {
	io.ReadWriter
	Resize(cols, rows int) error
	PID() int
	Exited() <-chan struct{}
	ExitCode() int
	Close() error
}

// State is what the terminal's shell is doing, from its shell-integration marks.
type State string

const (
	StateUnknown State = ""        // no shell integration (cmd, a TUI)
	StatePrompt  State = "prompt"  // waiting at the prompt
	StateRunning State = "running" // a command is running
	StateExited  State = "exited"
)

// Info describes a terminal for the window and for WhatsApp.
type Info struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Kind     string `json:"kind"` // shell | claude
	Shell    string `json:"shell,omitempty"`
	Cwd      string `json:"cwd"`
	State    State  `json:"state"`
	ExitCode int    `json:"exitCode"`
	// Reading: what runs is waiting for keys, not only taking its time.
	Reading bool `json:"reading,omitempty"`
	// Prompts counts the times the shell came back to its prompt: a command that
	// ends before anyone sees it run still shows.
	Prompts int       `json:"prompts"`
	Started time.Time `json:"started"`
	// LastOutput is when the terminal last printed something.
	LastOutput time.Time `json:"lastOutput"`
	// Claude is the Claude Code session id when Kind is claude.
	Claude string `json:"claude,omitempty"`
	// Account is the Claude account the session runs on ("" for the default).
	// A shell tab reports its own (CLAUDE_ACCOUNT, set by your account
	// commands), "default" when it has none; ClaudeDir is its CLAUDE_CONFIG_DIR.
	Account   string `json:"account,omitempty"`
	ClaudeDir string `json:"claudeDir,omitempty"`
	// Branch is the git branch of the folder (a short commit when detached).
	Branch string `json:"branch,omitempty"`
	// Remote is who else drives it right now: "" or "whatsapp".
	Remote string `json:"remote,omitempty"`
	// Color, Pinned and Order are how the tab shows in the list (kept across restarts).
	Color  string `json:"color,omitempty"`
	Pinned bool   `json:"pinned,omitempty"`
	Order  int    `json:"order"`
	Cols   int    `json:"cols"`
	Rows   int    `json:"rows"`
}

// Event is a change in a terminal, sent to its viewers next to the output.
type Event struct {
	Type string `json:"type"` // cwd | state | title | exit | remote
	Info Info   `json:"info"`
}

// Msg is what a viewer receives: output bytes or an event.
type Msg struct {
	Data  []byte
	Event *Event
}

// Spec says what to start.
type Spec struct {
	Kind  string   // shell (default) | claude
	Shell string   // pwsh | powershell | cmd | bash; "" = the configured default
	Argv  []string // explicit command line; overrides Shell
	Cwd   string
	Title string
	Env   []string // extra KEY=VALUE
	Cols  int
	Rows  int
	// Claude and Account describe a claude session (Kind claude), or the
	// account a restored shell tab had (with ClaudeDir).
	Claude, Account, ClaudeDir string
	// Prev is output from before (a restored tab) shown above the new console.
	Prev []byte
	// Color and Pinned carry a restored tab's look.
	Color  string
	Pinned bool
}

// Manager owns the open terminals.
type Manager struct {
	DataDir string
	Shell   string // default shell name or path
	// StartDir is where a terminal opens when nothing says otherwise.
	StartDir string
	// Blocks gives integrated shells a Warp-style prompt (folder on its own line)
	// instead of their own; Mark's window draws a block per command around it.
	Blocks bool
	Log    *slog.Logger
	// OnChange, if set, hears every event of every terminal (WhatsApp follows them).
	OnChange func(Event)
	// Host starts the process the consoles live in, apart from Mark (nil: they
	// live in this one, and end with it).
	Host Host
	// Asker starts the process that asks consoles who reads the keyboard (nil: a
	// question left on the screen is the only hint).
	Asker Asker
	// Env is added to every terminal's environment (MARK_CLAUDE_SETTINGS…).
	Env []string

	mu        sync.Mutex
	next      int
	terms     map[string]*Session
	st        state
	saveTimer *time.Timer
	restoring bool
	ask       asker
	hostAt    []byte // the host's address file, as last read
}

// ConsoleDir is where Mark's own console goes instead of the data folder (for
// tests, whose data folder is deleted while the console is still loaded).
var ConsoleDir string

// NewManager returns a manager; shell is the default shell ("" picks pwsh, then
// Windows PowerShell).
func NewManager(dataDir, shell string, log *slog.Logger) *Manager {
	if log == nil {
		log = slog.Default()
	}
	m := &Manager{DataDir: dataDir, Shell: shell, Blocks: true, Log: log, terms: map[string]*Session{}}
	m.loadState()
	go func() {
		for range time.Tick(5 * time.Second) {
			m.keepOutput()
			m.keepHost()
		}
	}()
	return m
}

const backlogSize = 768 << 10 // what a viewer that (re)attaches gets to see

// Session is one open terminal.
type Session struct {
	m  *Manager
	p  pty
	mu sync.Mutex
	in Info

	backlog  []byte
	resized  time.Time // when the console last changed size
	asked    time.Time // when the console asked where the cursor is; zero once answered
	nudge    bool      // its bash has yet to notice the new size
	held     [][]byte  // keys waiting for it to settle
	runs     int       // counts the times it left the prompt
	replayed bool      // taking in what it printed before, which starts nothing
	began    bool      // the shell said the command started
	bare     bool      // the prompt it waits at shows nothing
	modes    modes     // what programs turned on, now
	base     modes     // the same, where the backlog starts
	viewed   bool      // a window has drawn it already
	greeted  bool      // the console's own question at the start was answered
	key      string    // names the output kept for next time
	prev     []byte    // output from before Mark restarted, shown above
	shown    []byte    // what the window draws, as lines (it sends it); kept for next time
	shownSeq int
	savedSeq int    // the shownSeq kept on disk
	carry    []byte // an unfinished OSC sequence from the last read
	// screen is a copy of what the terminal shows, so Mark can read it (WhatsApp's
	// /pantalla) without the window.
	screen *mirror
	subs   map[chan Msg]struct{}
	closed bool
	done   chan struct{}
}

// Create starts a terminal.
func (m *Manager) Create(spec Spec) (*Session, error) {
	cwd := spec.Cwd
	if cwd == "" {
		cwd = m.startDir()
	}
	if st, err := os.Stat(cwd); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("no such folder: %s", cwd)
	}
	cols, rows := spec.Cols, spec.Rows
	if cols <= 0 {
		cols = 120
	}
	if rows <= 0 {
		rows = 32
	}
	kind := spec.Kind
	if kind == "" {
		kind = "shell"
	}
	argv, shellName := spec.Argv, ""
	if len(argv) == 0 {
		var err error
		shellName, argv, err = m.shellCommand(spec.Shell)
		if err != nil {
			return nil, err
		}
	}

	m.mu.Lock()
	m.next++
	id := strconv.Itoa(m.next)
	m.mu.Unlock()

	env := append(os.Environ(), "TERM_PROGRAM=Mark", "COLORTERM=truecolor", "MARK_TERMINAL="+id)
	if m.Blocks {
		env = append(env, "MARK_BLOCKS=1")
	}
	env = append(env, m.Env...)
	env = append(env, spec.Env...)
	p, err := m.start(id, argv, cwd, dedupeEnv(env), cols, rows, spec.Prev)
	if err != nil {
		return nil, err
	}
	title := spec.Title
	if title == "" {
		title = filepath.Base(argv[0])
		if shellName != "" {
			title = shellName
		}
	}
	s := &Session{m: m, p: p, subs: map[chan Msg]struct{}{}, done: make(chan struct{}), screen: newMirror(cols, rows),
		key: newKey(), prev: spec.Prev,
		in: Info{ID: id, Title: title, Kind: kind, Shell: shellName, Cwd: cwd, Started: time.Now(), LastOutput: time.Now(),
			Claude: spec.Claude, Account: spec.Account, ClaudeDir: spec.ClaudeDir, Branch: gitBranch(cwd), Cols: cols, Rows: rows, Color: spec.Color, Pinned: spec.Pinned, Order: m.next * 10}}
	m.mu.Lock()
	m.terms[id] = s
	m.mu.Unlock()
	s.run()
	s.note()
	m.visit(cwd)
	m.mu.Lock()
	m.saveLater()
	m.mu.Unlock()
	m.Log.Info("terminal opened", "id", id, "kind", kind, "cmd", argv[0], "cwd", cwd)
	return s, nil
}

// run follows the console: what it prints, and its end.
func (s *Session) run() {
	s.mu.Lock()
	state := s.in.State
	if state == StateRunning || state == StateUnknown {
		s.away() // it may be waiting for keys already (a profile that asks something)
		s.began = state == StateRunning
	}
	s.mu.Unlock()
	go s.read()
	if state == StateExited {
		return
	}
	go func() {
		<-s.p.Exited()
		s.mu.Lock()
		s.in.State, s.in.ExitCode = StateExited, s.p.ExitCode()
		s.mu.Unlock()
		s.emit("exit")
	}()
}

// Get returns an open terminal.
func (m *Manager) Get(id string) *Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.terms[id]
}

// List describes the open terminals, oldest first.
func (m *Manager) List() []Info {
	m.mu.Lock()
	all := make([]*Session, 0, len(m.terms))
	for _, s := range m.terms {
		all = append(all, s)
	}
	m.mu.Unlock()
	out := make([]Info, 0, len(all))
	for _, s := range all {
		out = append(out, s.Info())
	}
	sort.Slice(out, func(i, j int) bool { return listedBefore(out[i], out[j]) })
	return out
}

// Close kills a terminal and forgets it.
func (m *Manager) Close(id string) bool {
	m.mu.Lock()
	s := m.terms[id]
	delete(m.terms, id)
	m.mu.Unlock()
	if s == nil {
		return false
	}
	s.close()
	m.forget(s) // closed on purpose: not opened again next time
	m.Log.Info("terminal closed", "id", id)
	return true
}

// CloseAll kills every terminal (Mark is stopping); they open again next time.
func (m *Manager) CloseAll() {
	m.keepOutput()
	m.saveState()
	m.mu.Lock()
	if m.saveTimer != nil {
		m.saveTimer.Stop()
		m.saveTimer = nil
	}
	m.restoring = true // what closes now must not be saved as gone
	all := m.terms
	m.terms = map[string]*Session{}
	m.mu.Unlock()
	for _, s := range all {
		s.close()
	}
}

// Info describes the terminal now.
func (s *Session) Info() Info {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.in
}

// Done is closed when the terminal is closed.
func (s *Session) Done() <-chan struct{} { return s.done }

// Write types into the terminal. Enter at the prompt marks a command as running.
func (s *Session) Write(b []byte) (int, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return 0, errors.New("terminal closed")
	}
	changed := false
	if s.in.State == StatePrompt && bytes.ContainsAny(b, "\r\n") {
		s.in.State, changed = StateRunning, true
		s.away()
	}
	s.mu.Unlock()
	if changed {
		s.emit("state")
	}
	return len(b), s.typed(b)
}

// cursorReply is the terminal's answer to "where is the cursor?" (askCursor).
var cursorReply = regexp.MustCompile(`^\x1b\[\d+;\d+R$`)

const (
	askCursor = "\x1b[6n"
	askWho    = "\x1b[c" // the console, as it starts: what terminal is this?
	replyWho  = "\x1b[?61;4c"
)

// typed sends keys to the console, at a moment it can take them. While it waits
// to know where the cursor is, what reaches it gets out of order. And Git Bash
// notices a new size, which the window sets each time the input comes and goes,
// at the next key, and drops that key: a harmless one goes first. Keys wait, in
// order, a moment at most.
func (s *Session) typed(b []byte) error {
	if cursorReply.Match(b) {
		_, err := s.p.Write(b)
		s.mu.Lock()
		s.asked = time.Time{}
		s.mu.Unlock()
		return err
	}
	s.mu.Lock()
	wait := s.busyFor()
	if wait <= 0 && len(s.held) == 0 && !s.nudge {
		s.mu.Unlock()
		_, err := s.put(b)
		return err
	}
	if len(s.held) == 0 {
		go s.release()
	}
	s.held = append(s.held, append([]byte(nil), b...))
	s.mu.Unlock()
	return nil
}

// busyFor is how long the console may still need. Callers hold s.mu.
func (s *Session) busyFor() time.Duration {
	wait := 400*time.Millisecond - time.Since(s.asked)
	if s.in.Shell == "bash" {
		wait = max(wait, 120*time.Millisecond-time.Since(s.resized))
	}
	return wait
}

// release types what was held, in order.
func (s *Session) release() {
	for {
		s.mu.Lock()
		if len(s.held) == 0 || s.closed {
			s.held = nil
			s.mu.Unlock()
			return
		}
		b, wait, nudge := s.held[0], s.busyFor(), s.nudge
		s.nudge = nudge && wait > 0
		s.mu.Unlock()
		if wait > 0 {
			time.Sleep(min(wait, 5*time.Millisecond)) // the answer may come sooner
			continue
		}
		if nudge {
			_, _ = s.p.Write([]byte{0x1e}) // Ctrl+^, which integration.sh makes silent
			time.Sleep(30 * time.Millisecond)
		}
		_, _ = s.put(b)
		s.mu.Lock()
		if len(s.held) > 0 {
			s.held = s.held[1:] // only now: what comes meanwhile queues behind it
		}
		s.mu.Unlock()
	}
}

// put writes keys to the console.
func (s *Session) put(b []byte) (int, error) {
	if bytes.IndexByte(b, 3) >= 0 { // Ctrl+C
		s.m.ask.hush()
	}
	return s.p.Write(b)
}

// Paste types text as one bracketed paste, so a multi-line message arrives whole
// in a shell or in Claude Code instead of running line by line. An escape in the
// text could end the paste early and run what follows: it is dropped.
func (s *Session) Paste(text string) error {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\x1b", "")
	if !strings.Contains(text, "\n") {
		return s.typed([]byte(text))
	}
	return s.typed([]byte("\x1b[200~" + strings.ReplaceAll(text, "\n", "\r") + "\x1b[201~"))
}

// ready waits, half a second at most, until the shell reads its line: between
// showing its prompt and that moment, what arrives is echoed out of place.
func (s *Session) ready() {
	for end := time.Now().Add(500 * time.Millisecond); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		s.mu.Lock()
		at := s.in.State == StatePrompt && s.in.Kind != "claude"
		s.mu.Unlock()
		if !at {
			return
		}
		if reading, known := s.m.ask.ask(s.m.Asker, s.p.PID()); reading || !known {
			return
		}
	}
}

// Submit types text and presses Enter.
func (s *Session) Submit(text string) error {
	s.ready()
	if err := s.Paste(text); err != nil {
		return err
	}
	// A TUI reading a paste needs a moment before Enter, or it takes the
	// Enter as part of the pasted text.
	time.Sleep(60 * time.Millisecond)
	_, err := s.Write([]byte("\r"))
	return err
}

// Resize changes the console's size.
func (s *Session) Resize(cols, rows int) error {
	if cols < 2 || rows < 1 || cols > 1000 || rows > 500 {
		return errors.New("bad size")
	}
	s.mu.Lock()
	same := s.in.Cols == cols && s.in.Rows == rows
	s.in.Cols, s.in.Rows = cols, rows
	if !same {
		s.resized = time.Now()
		s.nudge = s.in.Shell == "bash" && s.in.State == StatePrompt
		s.screen.resize(cols, rows)
	}
	s.mu.Unlock()
	if same {
		return nil
	}
	return s.p.Resize(cols, rows)
}

// SetRemote records who else is driving the terminal ("" or "whatsapp").
func (s *Session) SetRemote(who string) {
	s.mu.Lock()
	s.in.Remote = who
	s.mu.Unlock()
	s.emit("remote")
}

// SetClaude records the Claude Code session the terminal runs now (it changes
// with /clear or /resume inside Claude).
func (s *Session) SetClaude(id string) {
	s.mu.Lock()
	changed := s.in.Claude != id
	s.in.Claude = id
	s.mu.Unlock()
	if changed {
		s.emit("claude")
	}
}

// BarePrompt says whether the prompt it waits at shows nothing on the screen
// (Mark's PowerShell blocks): the last line is then output, not a prompt.
func (s *Session) BarePrompt() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bare
}

// Screen is the text the terminal shows now, without colors, trailing spaces
// or empty lines at the end.
func (s *Session) Screen() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	lines := strings.Split(s.screen.String(), "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " \x00")
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}

// SetLook changes the tab's color and pin (nil: unchanged).
func (s *Session) SetLook(color *string, pinned *bool) {
	s.mu.Lock()
	if color != nil {
		s.in.Color = *color
	}
	if pinned != nil {
		s.in.Pinned = *pinned
	}
	s.mu.Unlock()
	s.emit("title")
}

// Reorder sets the tabs' order as the list shows it (ids, top to bottom).
func (m *Manager) Reorder(ids []string) {
	var moved []*Session
	defer func() {
		for _, s := range moved {
			s.note()
		}
	}()
	m.mu.Lock()
	for i, id := range ids {
		if s := m.terms[id]; s != nil {
			moved = append(moved, s)
			s.mu.Lock()
			s.in.Order = i
			s.mu.Unlock()
		}
	}
	m.saveLater()
	m.mu.Unlock()
}

// SetTitle renames the tab.
func (s *Session) SetTitle(t string) {
	s.mu.Lock()
	s.in.Title = t
	s.mu.Unlock()
	s.emit("title")
}

// Subscribe returns what the terminal printed so far and a channel with what
// follows. The channel closes when the terminal does or when the viewer falls
// too far behind (it reconnects and gets the backlog again).
func (s *Session) Subscribe() ([]byte, <-chan Msg, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := make(chan Msg, 512)
	backlog := append(s.base.sequence(), s.backlog...)
	if s.closed {
		close(ch)
		return backlog, ch, func() {}
	}
	s.subs[ch] = struct{}{}
	return backlog, ch, func() {
		s.mu.Lock()
		if _, ok := s.subs[ch]; ok {
			delete(s.subs, ch)
			close(ch)
		}
		s.mu.Unlock()
	}
}

// View says whether a window drew this terminal before, and marks it drawn. Its
// output then holds questions (colors, cursor, keyboard) that were answered
// back then: answering them again would type junk into what runs now.
func (s *Session) View() (again bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	again, s.viewed = s.viewed, true
	return again
}

// SetShown records what the window draws for this terminal, as plain lines
// with colors: what opens above it after Mark restarts.
func (s *Session) SetShown(b []byte) {
	s.mu.Lock()
	s.shown = b // empty: nothing run yet, nothing to show next time
	s.shownSeq++
	s.mu.Unlock()
}

// Prev is the output this terminal showed before Mark restarted (nil if new).
func (s *Session) Prev() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.prev
}

// Tail returns the last n bytes of output.
func (s *Session) Tail(n int) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n > len(s.backlog) {
		n = len(s.backlog)
	}
	return append([]byte(nil), s.backlog[len(s.backlog)-n:]...)
}

// keepUp waits, a moment at most, for a viewer with a lot still to draw. The
// console's pipe fills meanwhile and the program printing waits, as in any
// terminal; without it a big log would throw the viewer out to start over.
func (s *Session) keepUp() {
	for i := 0; i < 400; i++ {
		s.mu.Lock()
		behind := false
		for ch := range s.subs {
			behind = behind || len(ch) > cap(ch)/2
		}
		s.mu.Unlock()
		if !behind {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (s *Session) read() {
	buf := make([]byte, 32<<10)
	for {
		s.keepUp()
		n, err := s.p.Read(buf)
		if n > 0 {
			s.output(append([]byte(nil), buf[:n]...))
		}
		if err != nil {
			// The process ended or the tab closed. A process that ended on its own
			// keeps its tab, and its output, until the tab is closed.
			return
		}
	}
}

func (s *Session) output(data []byte) {
	s.mu.Lock()

	s.in.LastOutput = time.Now()
	// The console asks the terminal who it is as it starts, and holds the
	// program until it knows. The window may not be there yet: Mark answers.
	if !s.greeted && len(s.backlog) < 4096 {
		if i := bytes.Index(data, []byte(askWho)); i >= 0 {
			s.greeted = true
			data = append(append([]byte(nil), data[:i]...), data[i+len(askWho):]...)
			go func() { _, _ = s.p.Write([]byte(replyWho)) }()
		}
	}
	// It asks where the cursor is too, and waits. The window answers; with none,
	// Mark does, and the question is not left for a window to answer later.
	mine := false
	if bytes.Contains(data, []byte(askCursor)) {
		s.asked = time.Now()
		if mine = len(s.subs) == 0; mine {
			data = bytes.ReplaceAll(data, []byte(askCursor), nil)
		}
	}
	s.modes.feed(data)
	s.backlog = append(s.backlog, data...)
	if len(s.backlog) > backlogSize {
		cut := cutAt(s.backlog)
		s.base.feed(s.backlog[:cut])
		s.backlog = append([]byte(nil), s.backlog[cut:]...)
	}
	if !s.screen.feed(data) {
		s.m.Log.Warn("terminal screen copy reset", "id", s.in.ID)
	}
	if mine {
		row, col := s.screen.cursor()
		go func() { _ = s.typed([]byte(fmt.Sprintf("\x1b[%d;%dR", row, col))) }()
	}
	events := s.scanOSC(data)
	for ch := range s.subs {
		select {
		case ch <- Msg{Data: data}:
		default: // too slow: drop it, it will reconnect
			delete(s.subs, ch)
			close(ch)
		}
	}
	s.mu.Unlock()
	for _, e := range events {
		s.emit(e)
	}
}

// cutAt is where to start the part of a backlog that is kept: at a line, so a
// viewer doesn't begin inside an escape sequence.
func cutAt(backlog []byte) int {
	cut := len(backlog) - backlogSize
	if i := bytes.IndexByte(backlog[cut:], '\n'); i >= 0 && i < 4096 {
		cut += i + 1
	}
	return cut
}

// scanOSC follows the shell-integration marks in the output: OSC 7 (folder),
// OSC 133 (prompt and command) and OSC 0/2 (title). Callers hold s.mu.
func (s *Session) scanOSC(data []byte) []string {
	buf := data
	if len(s.carry) > 0 {
		buf = append(s.carry, data...)
		s.carry = nil
	}
	var events []string
	for {
		i := bytes.Index(buf, []byte("\x1b]"))
		if i < 0 {
			break
		}
		rest := buf[i+2:]
		end, termLen := bytes.IndexByte(rest, '\a'), 1
		if j := bytes.Index(rest, []byte("\x1b\\")); j >= 0 && (end < 0 || j < end) {
			end, termLen = j, 2
		}
		if end < 0 {
			if len(rest) < 4096 {
				s.carry = append([]byte(nil), buf[i:]...)
			}
			break
		}
		if e := s.applyOSC(string(rest[:end])); e != "" {
			events = append(events, e)
		}
		buf = rest[end+termLen:]
	}
	return events
}

func (s *Session) applyOSC(seq string) string {
	code, arg, _ := strings.Cut(seq, ";")
	switch code {
	case "7":
		if u, err := url.Parse(arg); err == nil && u.Path != "" {
			p := filepath.FromSlash(strings.TrimPrefix(u.Path, "/"))
			if len(p) < 2 || p[1] != ':' { // not a drive path: a Unix-style one
				p = filepath.FromSlash(u.Path)
			}
			if p != s.in.Cwd {
				s.in.Cwd = p
				s.in.Branch = gitBranch(p)
				return "cwd"
			}
		}
	case "9":
		// OSC 9;9;<path>: the folder, Windows Terminal style (cmd's prompt sends it).
		if p, ok := strings.CutPrefix(arg, "9;"); ok {
			p = strings.Trim(p, `"`)
			if p != "" && p != s.in.Cwd {
				s.in.Cwd = p
				s.in.Branch = gitBranch(p)
				return "cwd"
			}
		}
	case "133":
		mark, rest, _ := strings.Cut(arg, ";")
		if rest == "late" {
			// A block's header, written above a command as it starts to run
			// (Mark's PowerShell blocks): the prompt is long gone.
			break
		}
		switch mark {
		case "A", "B", "P": // P: waiting at a prompt that shows nothing (Mark's input is the prompt)
			// Back at the prompt: a checkout may have changed the branch.
			b := s.in.Branch
			if mark != "B" {
				s.bare = mark == "P"
				s.in.Branch = gitBranch(s.in.Cwd)
			}
			if s.in.State != StatePrompt {
				s.in.State = StatePrompt
				s.in.Reading = false
				s.in.Prompts++
				return "state"
			}
			if s.in.Branch != b {
				return "branch"
			}
		case "C":
			if s.in.State != StateRunning {
				s.in.State = StateRunning
				s.away()
				s.began = true
				return "state"
			}
			s.began = true
		}
	case "1337":
		// OSC 1337;MarkAccount=<name>;<dir>: the tab's Claude account, from
		// Mark's prompt (your work-claude, personal-claude… set it).
		if v, ok := strings.CutPrefix(arg, "MarkAccount="); ok && s.in.Kind != "claude" {
			name, dir, _ := strings.Cut(v, ";")
			if name == "" {
				name = "default"
			}
			if name != s.in.Account || dir != s.in.ClaudeDir {
				s.in.Account, s.in.ClaudeDir = name, dir
				return "account"
			}
		}
	case "0", "2":
		if s.in.Kind == "claude" && arg != "" {
			// Claude Code puts the task in the title; keep the tab's own name.
			return ""
		}
	}
	return ""
}

func (s *Session) emit(typ string) {
	ev := Event{Type: typ, Info: s.Info()}
	s.mu.Lock()
	for ch := range s.subs {
		select {
		case ch <- Msg{Event: &ev}:
		default:
		}
	}
	s.mu.Unlock()
	switch typ {
	case "cwd":
		s.m.visit(ev.Info.Cwd)
	case "title", "claude", "exit", "account":
		s.m.mu.Lock()
		s.m.saveLater()
		s.m.mu.Unlock()
	}
	s.note()
	if f := s.m.OnChange; f != nil {
		f(ev)
	}
}

func (s *Session) close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	for ch := range s.subs {
		close(ch)
	}
	s.subs = map[chan Msg]struct{}{}
	s.mu.Unlock()
	_ = s.p.Close()
	close(s.done)
}

// dedupeEnv keeps the last value of each variable (Windows names ignore case).
func dedupeEnv(env []string) []string {
	idx := map[string]int{}
	var out []string
	for _, kv := range env {
		k, _, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			continue
		}
		key := strings.ToUpper(k)
		if i, seen := idx[key]; seen {
			out[i] = kv
			continue
		}
		idx[key] = len(out)
		out = append(out, kv)
	}
	return out
}

// gitBranch is dir's git branch, read from .git/HEAD (no git run): the branch
// name, a short commit when detached, "" outside a repository. A worktree's
// .git file points to its own HEAD.
func gitBranch(dir string) string {
	for d, i := dir, 0; d != "" && i < 64; i++ {
		g := filepath.Join(d, ".git")
		if st, err := os.Stat(g); err == nil {
			head := filepath.Join(g, "HEAD")
			if !st.IsDir() {
				b, err := os.ReadFile(g)
				if err != nil {
					return ""
				}
				gd, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir:")
				if !ok {
					return ""
				}
				gd = strings.TrimSpace(gd)
				if !filepath.IsAbs(gd) {
					gd = filepath.Join(d, gd)
				}
				head = filepath.Join(gd, "HEAD")
			}
			b, err := os.ReadFile(head)
			if err != nil {
				return ""
			}
			h := strings.TrimSpace(string(b))
			if ref, ok := strings.CutPrefix(h, "ref: refs/heads/"); ok {
				return ref
			}
			if len(h) >= 7 {
				return h[:7]
			}
			return ""
		}
		up := filepath.Dir(d)
		if up == d {
			break
		}
		d = up
	}
	return ""
}

func newScreen(cols, rows int) vt10x.Terminal { return vt10x.New(vt10x.WithSize(cols, rows)) }
