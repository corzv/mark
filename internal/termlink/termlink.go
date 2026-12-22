// Package termlink lets WhatsApp follow a terminal of Mark's window: the owner's
// messages are typed into it, and what it answers goes back. For Claude Code the
// answers come from the session's transcript (clean text, tool by tool) and its
// permission requests become Mark approvals through a hook; for a shell, the
// output of each command is sent when the prompt comes back.
//
// It implements bridge.Terminals.
package termlink

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mark/internal/bridge"
	"mark/internal/claude"
	"mark/internal/term"
)

// Link connects the window's terminals to WhatsApp.
type Link struct {
	Terms *term.Manager
	// Say sends the owner a WhatsApp message.
	Say func(string)
	// Approve judges a tool call, asking the owner when the policy says so
	// (bridge.ApproveTerminal).
	Approve func(ctx context.Context, tool string, input map[string]any, cwd string, tainted bool) (bridge.Verdict, string)
	// ConfigDir is an account's CLAUDE_CONFIG_DIR ("" = Claude's default, ~/.claude).
	ConfigDir func(account string) string
	// ProgressEvery spaces the "⚙️ tool" lines sent while Claude works.
	ProgressEvery time.Duration
	Log           *slog.Logger

	mu          sync.Mutex
	cur         *follow
	transcripts map[string]string // terminal id → transcript path, from Claude's SessionStart hook
}

type follow struct {
	s       *term.Session
	cancel  context.CancelFunc
	tainted atomic.Bool
	cmd     chan string // shell commands typed from WhatsApp, to send their output
}

var _ bridge.Terminals = (*Link)(nil)

func view(in term.Info) bridge.TermView {
	return bridge.TermView{ID: in.ID, Title: in.Title, Kind: in.Kind, Cwd: in.Cwd, State: string(in.State)}
}

// List describes the open terminals.
func (l *Link) List() []bridge.TermView {
	var out []bridge.TermView
	for _, in := range l.Terms.List() {
		out = append(out, view(in))
	}
	return out
}

// Attach starts following terminal id.
func (l *Link) Attach(id string) (bridge.TermView, error) {
	s := l.Terms.Get(id)
	if s == nil {
		return bridge.TermView{}, fmt.Errorf("No hay una terminal %s abierta. /term lista las que hay.", id)
	}
	in := s.Info()
	if in.State == term.StateExited {
		return bridge.TermView{}, fmt.Errorf("La terminal %s ya terminó.", id)
	}
	l.mu.Lock()
	if l.cur != nil && l.cur.s == s {
		l.mu.Unlock()
		return view(in), nil
	}
	old := l.cur
	ctx, cancel := context.WithCancel(context.Background())
	f := &follow{s: s, cancel: cancel, cmd: make(chan string, 8)}
	l.cur = f
	l.mu.Unlock()
	if old != nil {
		old.cancel()
		old.s.SetRemote("")
	}
	s.SetRemote("whatsapp")
	go l.watchClosed(ctx, f)
	if l.claudeIn(in) {
		go l.watchTranscript(ctx, f)
	} else {
		go l.watchShell(ctx, f)
	}
	l.Log.Info("whatsapp follows a terminal", "id", id, "kind", in.Kind)
	return view(in), nil
}

// Detach stops following.
func (l *Link) Detach() (bridge.TermView, bool) {
	l.mu.Lock()
	f := l.cur
	l.cur = nil
	l.mu.Unlock()
	if f == nil {
		return bridge.TermView{}, false
	}
	f.cancel()
	f.s.SetRemote("")
	return view(f.s.Info()), true
}

// Attached is the followed terminal.
func (l *Link) Attached() (bridge.TermView, bool) {
	f := l.followed()
	if f == nil {
		return bridge.TermView{}, false
	}
	return view(f.s.Info()), true
}

// claudeIn reports whether a Claude Code session runs in the terminal: one of
// Mark's claude tabs, or a shell where you typed claude (its hook told Mark the
// session) and it is still running. WhatsApp then follows the conversation.
func (l *Link) claudeIn(in term.Info) bool {
	if in.Kind == "claude" {
		return true
	}
	l.mu.Lock()
	known := l.transcripts[in.ID] != ""
	l.mu.Unlock()
	return known && in.State == term.StateRunning
}

func (l *Link) followed() *follow {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cur
}

// Submit types the owner's message and presses Enter.
func (l *Link) Submit(text string) error {
	f := l.followed()
	if f == nil {
		return errors.New("no terminal followed")
	}
	if !l.claudeIn(f.s.Info()) {
		select {
		case f.cmd <- text:
		default:
		}
	}
	return f.s.Submit(text)
}

// Keys presses keys: "1", "enter", "esc", "up up enter", "ctrl+c"…
func (l *Link) Keys(spec string) error {
	f := l.followed()
	if f == nil {
		return errors.New("no terminal followed")
	}
	seqs, err := parseKeys(spec)
	if err != nil {
		return err
	}
	for i, seq := range seqs {
		if i > 0 {
			time.Sleep(40 * time.Millisecond) // a TUI takes one key at a time
		}
		if _, err := f.s.Write([]byte(seq)); err != nil {
			return err
		}
	}
	return nil
}

// Screen is what terminal id ("" = the followed one) shows.
func (l *Link) Screen(id string) (string, error) {
	var s *term.Session
	if id == "" {
		if f := l.followed(); f != nil {
			s = f.s
		}
	} else {
		s = l.Terms.Get(id)
	}
	if s == nil {
		return "", errors.New("No hay esa terminal. /term lista las abiertas.")
	}
	return s.Screen(), nil
}

// Interrupt stops what the followed terminal is doing.
func (l *Link) Interrupt() {
	f := l.followed()
	if f == nil {
		return
	}
	key := "\x03"
	if l.claudeIn(f.s.Info()) {
		key = "\x1b" // Esc stops Claude Code's turn; Ctrl+C twice would quit it
	}
	_, _ = f.s.Write([]byte(key))
}

func (l *Link) watchClosed(ctx context.Context, f *follow) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-f.s.Done():
		case <-tick.C:
			if f.s.Info().State != term.StateExited {
				continue
			}
		}
		l.mu.Lock()
		mine := l.cur == f
		if mine {
			l.cur = nil
		}
		l.mu.Unlock()
		if mine {
			f.cancel()
			l.Say("🖥️ La terminal " + f.s.Info().ID + " se cerró; ya no la sigo. Lo que escribas vuelve a Mark.")
		}
		return
	}
}

// ---------- shells ----------

// watchShell sends the output of each command typed from WhatsApp once the
// shell is back at its prompt (or quiet, for a shell without integration).
func (l *Link) watchShell(ctx context.Context, f *follow) {
	for {
		var cmd string
		select {
		case <-ctx.Done():
			return
		case cmd = <-f.cmd:
		}
		start := time.Now()
		warned := false
		time.Sleep(300 * time.Millisecond)
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(400 * time.Millisecond):
			}
			in := f.s.Info()
			quiet := time.Since(in.LastOutput)
			done := in.State == term.StatePrompt && quiet > 250*time.Millisecond ||
				in.State == term.StateUnknown && quiet > 2500*time.Millisecond ||
				in.State == term.StateExited
			if done {
				l.Say(commandOutput(f.s.Screen(), cmd, f.s.BarePrompt()))
				break
			}
			if !warned && time.Since(start) > 30*time.Second {
				warned = true
				l.Say("⏳ Sigue corriendo. /pantalla para ver cómo va, /k ctrl+c para cortarlo.")
			}
		}
	}
}

// commandOutput picks from a screen what follows the line where cmd was typed,
// without the new prompt (bare: it shows none).
func commandOutput(screen, cmd string, bare bool) string {
	lines := strings.Split(screen, "\n")
	first := strings.TrimSpace(strings.SplitN(cmd, "\n", 2)[0])
	from := -1
	for i := len(lines) - 1; i >= 0; i-- {
		if first != "" && strings.Contains(lines[i], first) {
			from = i + 1
			break
		}
	}
	if from < 0 {
		from = max(0, len(lines)-30)
	}
	out := lines[from:]
	if n := len(out); n > 0 && !bare {
		out = out[:n-1] // the prompt that came back
	}
	text := strings.TrimRight(strings.Join(out, "\n"), "\n ")
	if strings.TrimSpace(text) == "" {
		return "✅ Listo (sin salida)."
	}
	if r := []rune(text); len(r) > 3500 {
		text = "…" + string(r[len(r)-3500:])
	}
	return "```\n" + text + "\n```"
}

// ---------- Claude Code ----------

type transcriptLine struct {
	Type        string `json:"type"`
	IsSidechain bool   `json:"isSidechain"`
	Message     *struct {
		Content    json.RawMessage `json:"content"`
		StopReason string          `json:"stop_reason"`
	} `json:"message"`
}

type block struct {
	Type  string          `json:"type"`
	Text  string          `json:"text"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

// watchTranscript follows the session's transcript and sends Claude's replies and
// a line per tool (spaced by ProgressEvery) to WhatsApp.
func (l *Link) watchTranscript(ctx context.Context, f *follow) {
	var (
		path         string
		off          int64
		partial      []byte
		lastProgress time.Time
	)
	tick := time.NewTicker(700 * time.Millisecond)
	defer tick.Stop()
	for {
		in := f.s.Info()
		if p := l.transcriptPath(in); p != "" && p != path {
			// A session that already has a transcript (the one open when WhatsApp
			// took over, or one resumed) sends only what comes from now on; a new
			// one (/clear) sends everything.
			off = 0
			if st, err := os.Stat(p); err == nil {
				off = st.Size()
				f.tainted.Store(f.tainted.Load() || scanTaint(p))
			}
			path, partial = p, nil
		}
		if path != "" {
			chunk, n, err := readFrom(path, off)
			if err == nil && len(chunk) > 0 {
				off = n
				data := append(partial, chunk...)
				i := bytes.LastIndexByte(data, '\n')
				if i < 0 {
					partial = data
				} else {
					partial = append([]byte(nil), data[i+1:]...)
					for _, line := range bytes.Split(data[:i], []byte("\n")) {
						l.transcriptEvent(f, line, &lastProgress)
					}
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (l *Link) transcriptEvent(f *follow, line []byte, lastProgress *time.Time) {
	var tl transcriptLine
	if json.Unmarshal(line, &tl) != nil || tl.Type != "assistant" || tl.IsSidechain || tl.Message == nil {
		return
	}
	var blocks []block
	if json.Unmarshal(tl.Message.Content, &blocks) != nil {
		return
	}
	for _, b := range blocks {
		switch b.Type {
		case "text":
			if t := strings.TrimSpace(b.Text); t != "" {
				l.Say(t)
			}
		case "tool_use":
			if bridge.ReadsOutside(b.Name) {
				f.tainted.Store(true)
			}
			if b.Name == "AskUserQuestion" {
				l.Say(questionText(b.Input))
				continue
			}
			if time.Since(*lastProgress) >= l.ProgressEvery {
				*lastProgress = time.Now()
				l.Say("⚙️ " + claude.SummarizeTool(b.Name, b.Input))
			}
		}
	}
}

// questionText shows Claude's multiple-choice question with the keys that answer it.
func questionText(raw json.RawMessage) string {
	var in struct {
		Questions []struct {
			Question string `json:"question"`
			Options  []struct {
				Label string `json:"label"`
			} `json:"options"`
		} `json:"questions"`
	}
	_ = json.Unmarshal(raw, &in)
	var sb strings.Builder
	sb.WriteString("❓ *Claude pregunta*")
	for _, q := range in.Questions {
		sb.WriteString("\n" + q.Question)
		for i, o := range q.Options {
			fmt.Fprintf(&sb, "\n%d. %s", i+1, o.Label)
		}
	}
	sb.WriteString("\nResponde con /k y el número (/k 1), o /k down enter para moverte. /pantalla para ver el menú.")
	return sb.String()
}

// transcriptPath is where the terminal's Claude session writes its transcript.
func (l *Link) transcriptPath(in term.Info) string {
	l.mu.Lock()
	p := l.transcripts[in.ID]
	l.mu.Unlock()
	if p != "" || in.Claude == "" {
		return p
	}
	dir := ""
	if l.ConfigDir != nil {
		dir = l.ConfigDir(in.Account)
	}
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".claude")
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "projects", "*", in.Claude+".jsonl"))
	if len(matches) > 0 {
		return matches[0]
	}
	// Not written yet: Claude creates it with the first message, in the folder
	// named after the working directory.
	return filepath.Join(dir, "projects", projectDirName(in.Cwd), in.Claude+".jsonl")
}

// projectDirName is how Claude Code names a working directory's folder under
// projects/: every character that is not a letter or digit becomes "-".
func projectDirName(cwd string) string {
	b := []byte(cwd)
	for i, c := range b {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			b[i] = '-'
		}
	}
	return string(b)
}

func readFrom(path string, off int64) ([]byte, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, off, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, off, err
	}
	if st.Size() < off { // rewritten
		off = 0
	}
	if st.Size() == off {
		return nil, off, nil
	}
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		return nil, off, err
	}
	b, err := io.ReadAll(io.LimitReader(f, 4<<20))
	return b, off + int64(len(b)), err
}

// scanTaint reports whether the session already used a tool that reads outside content.
func scanTaint(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 32<<20)
	for sc.Scan() {
		line := sc.Bytes()
		if !bytes.Contains(line, []byte(`"tool_use"`)) {
			continue
		}
		var tl transcriptLine
		if json.Unmarshal(line, &tl) != nil || tl.Message == nil {
			continue
		}
		var blocks []block
		_ = json.Unmarshal(tl.Message.Content, &blocks)
		for _, b := range blocks {
			if b.Type == "tool_use" && bridge.ReadsOutside(b.Name) {
				return true
			}
		}
	}
	return false
}

// ---------- hooks ----------

// HookInput is what Claude Code sends its hooks (the fields Mark reads).
type HookInput struct {
	Event          string         `json:"hook_event_name"`
	SessionID      string         `json:"session_id"`
	TranscriptPath string         `json:"transcript_path"`
	Cwd            string         `json:"cwd"`
	ToolName       string         `json:"tool_name"`
	ToolInput      map[string]any `json:"tool_input"`
}

// HandleHook answers a hook of Claude Code running in terminal id (`mark hook
// terminal` forwards it here). The answer is the hook's stdout; empty leaves
// Claude Code to do what it does without the hook.
func (l *Link) HandleHook(ctx context.Context, id string, body []byte) ([]byte, error) {
	var in HookInput
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, err
	}
	s := l.Terms.Get(id)
	if s == nil {
		return nil, nil
	}
	switch in.Event {
	case "SessionStart":
		if in.SessionID != "" {
			s.SetClaude(in.SessionID)
		}
		if in.TranscriptPath != "" {
			l.mu.Lock()
			if l.transcripts == nil {
				l.transcripts = map[string]string{}
			}
			l.transcripts[id] = in.TranscriptPath
			l.mu.Unlock()
		}
	case "PreToolUse", "PermissionRequest":
		f := l.followed()
		// At the desk Claude Code decides and asks in the terminal, as always.
		// Questions are menus, answered with /k.
		if f == nil || f.s != s || in.ToolName == "AskUserQuestion" {
			return nil, nil
		}
		cwd := in.Cwd
		if cwd == "" {
			cwd = s.Info().Cwd
		}
		// While WhatsApp drives, every tool call goes through Mark's policy
		// (PreToolUse runs whatever Claude Code's permission mode is), and what
		// Claude Code itself would ask in the terminal comes to WhatsApp.
		verdict, msg := l.Approve(ctx, in.ToolName, in.ToolInput, cwd, f.tainted.Load())
		if in.Event == "PreToolUse" {
			switch verdict {
			case bridge.VerdictAllowed:
				return nil, nil // Claude Code's own checks still apply
			case bridge.VerdictApproved:
				return preToolUse("allow", "Approved by the owner on WhatsApp")
			}
			return preToolUse("deny", msg)
		}
		dec := map[string]any{"behavior": "allow"}
		if verdict == bridge.VerdictDenied {
			dec = map[string]any{"behavior": "deny", "message": msg}
		}
		return json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "PermissionRequest", "decision": dec}})
	}
	return nil, nil
}

func preToolUse(decision, reason string) ([]byte, error) {
	return json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName": "PreToolUse", "permissionDecision": decision, "permissionDecisionReason": reason}})
}

// ---------- keys ----------

var keyNames = map[string]string{
	"enter": "\r", "intro": "\r", "return": "\r", "⏎": "\r",
	"esc": "\x1b", "escape": "\x1b",
	"tab": "\t", "shift+tab": "\x1b[Z", "stab": "\x1b[Z",
	"up": "\x1b[A", "arriba": "\x1b[A", "↑": "\x1b[A",
	"down": "\x1b[B", "abajo": "\x1b[B", "↓": "\x1b[B",
	"right": "\x1b[C", "derecha": "\x1b[C", "→": "\x1b[C",
	"left": "\x1b[D", "izquierda": "\x1b[D", "←": "\x1b[D",
	"space": " ", "espacio": " ",
	"backspace": "\x7f", "borrar": "\x7f",
	"home": "\x1b[H", "end": "\x1b[F", "pgup": "\x1b[5~", "pgdn": "\x1b[6~",
}

func parseKeys(spec string) ([]string, error) {
	var out []string
	for _, tok := range strings.Fields(spec) {
		low := strings.ToLower(tok)
		if seq, ok := keyNames[low]; ok {
			out = append(out, seq)
			continue
		}
		if k, ok := strings.CutPrefix(low, "ctrl+"); ok && len(k) == 1 && k[0] >= 'a' && k[0] <= 'z' {
			out = append(out, string(rune(k[0]&0x1f)))
			continue
		}
		out = append(out, tok) // text: digits, letters, words
	}
	if len(out) == 0 {
		return nil, errors.New("sin teclas")
	}
	return out, nil
}
