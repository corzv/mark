// Package claude runs Claude Code headless as a long-lived process: messages are
// written to its stdin as stream-json (so the owner can steer it mid-task) and its
// stream-json output is turned into events.
package claude

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

var (
	// ErrSessionNotFound means --resume pointed at a session Claude Code no longer has.
	ErrSessionNotFound = errors.New("claude session not found")
	// ErrKilled means the process was killed on purpose.
	ErrKilled = errors.New("claude process killed")
)

// EventKind identifies what a streamed event carries.
type EventKind int

const (
	EventInit      EventKind = iota + 1 // session started; SessionID is set
	EventText                           // assistant text meant for the user
	EventTool                           // assistant called a tool
	EventRateLimit                      // account usage update
	EventResult                         // a turn finished; Result is set
)

// RateWindow is the usage of one rate-limit window (five_hour, seven_day…).
type RateWindow struct {
	Utilization float64
	ResetsAt    time.Time
}

// RateLimit is the latest usage snapshot reported by Claude Code.
type RateLimit struct {
	Status  string
	Windows map[string]RateWindow
}

// Result is the outcome of one turn.
type Result struct {
	SessionID string
	Text      string
	IsError   bool
	CostUSD   float64
	Turns     int
	Duration  time.Duration
}

// Event is one meaningful item of a session.
type Event struct {
	Kind        EventKind
	SessionID   string
	Text        string
	ToolName    string
	ToolInput   string
	ToolSummary string
	RateLimit   RateLimit
	Result      Result
}

// Request describes how to start a session process.
type Request struct {
	SessionID            string // resume this session when set
	ConfigDir            string // CLAUDE_CONFIG_DIR; empty = Claude's default
	WorkDir              string
	AppendSystemPrompt   string
	AllowedTools         []string
	DisallowedTools      []string
	Model                string
	MCPConfig            string   // JSON for --mcp-config
	PermissionPromptTool string   // e.g. mcp__mark__approve
	AddDirs              []string // extra directories Claude may read (e.g. the WhatsApp inbox)
	ExtraEnv             []string
	// Settings is extra settings JSON (--settings), e.g. Mark's PreToolUse guard hook.
	Settings string
	// Isolated runs a session for someone other than the owner: only the built-in
	// tools in Tools (--tools; none when empty), none of the owner's settings,
	// CLAUDE.md or MCP servers (--restricted --strict-mcp-config), and SystemPrompt
	// replaces Claude Code's.
	Isolated     bool
	Tools        []string
	SystemPrompt string
}

// Process is a running Claude Code session.
type Process interface {
	Send(text string) error // queue a user message; accepted even mid-turn
	Close()                 // graceful: close stdin, kill if it doesn't exit
	Kill()                  // kill the whole process tree now
	Done() <-chan struct{}  // closed when the process exits
	Err() error             // why it exited (nil, ErrKilled, ErrSessionNotFound…)
}

// Runner launches Claude Code.
type Runner struct {
	path string
	log  *slog.Logger
}

// NewRunner resolves the Claude Code executable.
func NewRunner(configuredPath string, log *slog.Logger) (*Runner, error) {
	p, err := ResolvePath(configuredPath)
	if err != nil {
		return nil, err
	}
	log.Info("claude code resolved", "path", p)
	return &Runner{path: p, log: log}, nil
}

// ResolvePath finds the claude executable. On Windows it prefers the native
// claude.exe behind the npm .cmd/.ps1 shim, so arguments never go through cmd.exe.
func ResolvePath(configured string) (string, error) {
	name := configured
	if name == "" {
		name = "claude"
	}
	p, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf("claude code not found (%q): %w", name, err)
	}
	if runtime.GOOS == "windows" && !strings.EqualFold(filepath.Ext(p), ".exe") {
		native := filepath.Join(filepath.Dir(p), "node_modules", "@anthropic-ai", "claude-code", "bin", "claude.exe")
		if _, err := os.Stat(native); err == nil {
			return native, nil
		}
	}
	return p, nil
}

// Start launches a session process. onEvent is called from a single goroutine.
// Cancelling ctx kills the process tree.
func (r *Runner) Start(ctx context.Context, req Request, onEvent func(Event)) (Process, error) {
	var (
		cmd    *exec.Cmd
		stdin  io.WriteCloser
		stdout io.ReadCloser
		stderr *tailBuffer
	)
	// Claude Code updates itself by replacing its executable; caught halfway it
	// can't start for a few seconds. Wait it out instead of failing the message.
	for try := 0; ; try++ {
		cmd = exec.Command(r.path, buildArgs(req)...)
		cmd.Dir = req.WorkDir
		cmd.Env = append(buildEnv(req.ConfigDir), req.ExtraEnv...)
		setProcAttr(cmd)
		var err error
		if stdin, err = cmd.StdinPipe(); err != nil {
			return nil, err
		}
		if stdout, err = cmd.StdoutPipe(); err != nil {
			return nil, err
		}
		stderr = &tailBuffer{max: 8 << 10}
		cmd.Stderr = stderr
		err = cmd.Start()
		if err == nil {
			break
		}
		if try >= StartRetries || !beingReplaced(err) {
			return nil, fmt.Errorf("start claude: %w", err)
		}
		if r.log != nil {
			r.log.Warn("claude code is being updated; trying again", "err", err)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(StartRetryWait):
		}
	}

	p := &process{cmd: cmd, stdin: stdin, done: make(chan struct{}), log: r.log}
	go func() {
		select {
		case <-ctx.Done():
			p.Kill()
		case <-p.done:
		}
	}()
	go p.read(stdout, stderr, onEvent)
	return p, nil
}

type process struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	done   chan struct{}
	err    error
	killed atomic.Bool
	sendMu sync.Mutex
	log    *slog.Logger
}

type userMessage struct {
	Type    string `json:"type"`
	Message struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	} `json:"message"`
}

func (p *process) Send(text string) error {
	var m userMessage
	m.Type = "user"
	m.Message.Role = "user"
	m.Message.Content = text
	line, err := json.Marshal(m)
	if err != nil {
		return err
	}
	p.sendMu.Lock()
	defer p.sendMu.Unlock()
	select {
	case <-p.done:
		return errors.New("claude process has exited")
	default:
	}
	_, err = p.stdin.Write(append(line, '\n'))
	return err
}

func (p *process) Close() {
	p.sendMu.Lock()
	_ = p.stdin.Close()
	p.sendMu.Unlock()
	go func() {
		select {
		case <-p.done:
		case <-time.After(10 * time.Second):
			p.Kill()
		}
	}()
}

func (p *process) Kill() {
	select {
	case <-p.done:
		return
	default:
	}
	p.killed.Store(true)
	killTree(p.cmd.Process.Pid)
}

func (p *process) Done() <-chan struct{} { return p.done }

// PID is the Claude Code process id.
func (p *process) PID() int {
	if p.cmd.Process == nil {
		return 0
	}
	return p.cmd.Process.Pid
}
func (p *process) Err() error { <-p.done; return p.err }

func (p *process) read(stdout io.Reader, stderr *tailBuffer, onEvent func(Event)) {
	start := time.Now()
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for sc.Scan() {
		if res, ok := handleLine(sc.Bytes(), onEvent); ok {
			res.Duration = time.Since(start)
			onEvent(Event{Kind: EventResult, Result: res})
			start = time.Now()
		}
	}
	if err := sc.Err(); err != nil {
		p.log.Warn("claude stream read error", "err", err)
		_, _ = io.Copy(io.Discard, stdout)
	}
	waitErr := p.cmd.Wait()
	switch {
	case p.killed.Load():
		p.err = ErrKilled
	case strings.Contains(stderr.String(), "No conversation found"):
		p.err = ErrSessionNotFound
	case waitErr != nil:
		p.err = fmt.Errorf("claude exited: %v: %s", waitErr, strings.TrimSpace(stderr.String()))
	}
	close(p.done)
}

func buildArgs(req Request) []string {
	args := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose"}
	if req.SessionID != "" {
		args = append(args, "--resume", req.SessionID)
	}
	if req.Isolated {
		args = append(args, "--restricted", "--strict-mcp-config", "--tools", strings.Join(req.Tools, ","))
	}
	if req.SystemPrompt != "" || req.AppendSystemPrompt != "" {
		// Mark's prompts change between launches (a person's permissions, the
		// agenda): a resumed conversation must not keep the one recorded first.
		args = append(args, "--system-prompt-snapshot", "off")
	}
	if req.SystemPrompt != "" {
		args = append(args, "--system-prompt", req.SystemPrompt)
	}
	if req.AppendSystemPrompt != "" {
		args = append(args, "--append-system-prompt", req.AppendSystemPrompt)
	}
	if req.Settings != "" {
		args = append(args, "--settings", req.Settings)
	}
	if len(req.AllowedTools) > 0 {
		args = append(args, "--allowedTools", strings.Join(req.AllowedTools, ","))
	}
	if len(req.DisallowedTools) > 0 {
		args = append(args, "--disallowedTools", strings.Join(req.DisallowedTools, ","))
	}
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	if req.MCPConfig != "" {
		args = append(args, "--mcp-config", req.MCPConfig)
	}
	if req.PermissionPromptTool != "" {
		args = append(args, "--permission-prompt-tool", req.PermissionPromptTool)
	}
	for _, d := range req.AddDirs {
		args = append(args, "--add-dir", d)
	}
	return args
}

// Path is the Claude Code executable.
func (r *Runner) Path() string { return r.path }

// Env is the environment for a Claude Code process on the account whose
// CLAUDE_CONFIG_DIR is configDir ("" = Claude's default).
func Env(configDir string) []string { return buildEnv(configDir) }

// buildEnv inherits the environment but controls which Claude account is used.
func buildEnv(configDir string) []string {
	env := make([]string, 0, len(os.Environ())+1)
	for _, kv := range os.Environ() {
		key := strings.ToUpper(strings.SplitN(kv, "=", 2)[0])
		switch key {
		case "CLAUDE_CONFIG_DIR", "CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT":
			continue
		}
		env = append(env, kv)
	}
	if configDir != "" {
		env = append(env, "CLAUDE_CONFIG_DIR="+configDir)
	}
	return env
}

type contentBlock struct {
	Type  string          `json:"type"`
	Text  string          `json:"text"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

type rawEvent struct {
	Type            string  `json:"type"`
	Subtype         string  `json:"subtype"`
	SessionID       string  `json:"session_id"`
	ParentToolUseID *string `json:"parent_tool_use_id"`
	Message         *struct {
		Content []contentBlock `json:"content"`
	} `json:"message"`
	Result        string  `json:"result"`
	IsError       bool    `json:"is_error"`
	TotalCostUSD  float64 `json:"total_cost_usd"`
	NumTurns      int     `json:"num_turns"`
	RateLimitInfo *struct {
		Status         string `json:"status"`
		UnifiedWindows map[string]struct {
			Utilization float64 `json:"utilization"`
			ResetsAt    int64   `json:"resetsAt"`
		} `json:"unifiedWindows"`
	} `json:"rate_limit_info"`
}

// handleLine parses one stream-json line, emitting events. A "result" line is
// returned instead of emitted, with ok = true.
func handleLine(line []byte, onEvent func(Event)) (Result, bool) {
	var ev rawEvent
	if err := json.Unmarshal(line, &ev); err != nil {
		return Result{}, false
	}
	switch ev.Type {
	case "system":
		if ev.Subtype == "init" {
			onEvent(Event{Kind: EventInit, SessionID: ev.SessionID})
		}
	case "assistant":
		if ev.Message == nil {
			return Result{}, false
		}
		subagent := ev.ParentToolUseID != nil && *ev.ParentToolUseID != ""
		for _, block := range ev.Message.Content {
			switch block.Type {
			case "text":
				if !subagent && strings.TrimSpace(block.Text) != "" {
					onEvent(Event{Kind: EventText, Text: block.Text})
				}
			case "tool_use":
				onEvent(Event{
					Kind:        EventTool,
					ToolName:    block.Name,
					ToolInput:   string(block.Input),
					ToolSummary: SummarizeTool(block.Name, block.Input),
				})
			}
		}
	case "rate_limit_event":
		if ev.RateLimitInfo == nil {
			return Result{}, false
		}
		rl := RateLimit{Status: ev.RateLimitInfo.Status, Windows: map[string]RateWindow{}}
		for name, w := range ev.RateLimitInfo.UnifiedWindows {
			rl.Windows[name] = RateWindow{Utilization: w.Utilization, ResetsAt: time.Unix(w.ResetsAt, 0)}
		}
		onEvent(Event{Kind: EventRateLimit, RateLimit: rl})
	case "result":
		return Result{
			SessionID: ev.SessionID,
			Text:      ev.Result,
			IsError:   ev.IsError,
			CostUSD:   ev.TotalCostUSD,
			Turns:     ev.NumTurns,
		}, true
	}
	return Result{}, false
}

// SummarizeTool renders a tool call as one short human line.
func SummarizeTool(name string, input json.RawMessage) string {
	var in map[string]any
	_ = json.Unmarshal(input, &in)
	str := func(key string) string {
		s, _ := in[key].(string)
		return s
	}
	detail := ""
	switch name {
	case "Bash", "PowerShell":
		detail = firstLine(str("command"))
	case "Read", "Write", "Edit", "MultiEdit", "NotebookEdit":
		detail = filepath.Base(str("file_path"))
	case "Grep", "Glob":
		detail = str("pattern")
	case "WebFetch":
		detail = str("url")
	case "WebSearch":
		detail = str("query")
	case "Task", "Agent":
		detail = str("description")
	}
	if detail == "" {
		return name
	}
	return name + ": " + Truncate(detail, 80)
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i] + " …"
	}
	return s
}

// Truncate shortens s to max runes, adding an ellipsis.
func Truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}

// tailBuffer keeps only the last max bytes written to it.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.max {
		t.buf = t.buf[len(t.buf)-t.max:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}

// StartRetries and StartRetryWait bound the wait for an update of Claude Code.
var (
	StartRetries   = 8
	StartRetryWait = 3 * time.Second
)

// beingReplaced reports whether starting failed because the executable is half
// written or locked (Windows: bad format, wrong machine type, in use, missing).
func beingReplaced(err error) bool {
	if runtime.GOOS != "windows" {
		return false
	}
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	switch errno {
	case 2, 5, 32, 193, 216: // file not found, access denied, sharing violation, bad exe format, machine type mismatch
		return true
	}
	return false
}
