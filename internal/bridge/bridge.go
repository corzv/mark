// Package bridge connects the owner's messages to a live Claude Code session: it
// starts/resumes the process, streams replies back as chat messages, routes tool
// approvals and questions to the owner, and handles chat commands.
package bridge

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	"mark/internal/alert"
	"mark/internal/chat"
	"mark/internal/claude"
	"mark/internal/config"
	"mark/internal/grants"
	"mark/internal/guard"
	"mark/internal/mcpserver"
	"mark/internal/pending"
	"mark/internal/policy"
	"mark/internal/secret"
	"mark/internal/store"
	"mark/internal/totp"
	"mark/prompts"
)

// Messenger is Mark's WhatsApp line.
type Messenger interface {
	Send(ctx context.Context, text string) error // to the owner
	SendTo(ctx context.Context, phone, text string) error
	SendFile(ctx context.Context, path, caption string) error // to the owner
	SendPoll(ctx context.Context, question string, options []string) (string, error)
	SetTyping(ctx context.Context, typing bool) error
}

// Transcriber turns audio files into text.
type Transcriber interface {
	Transcribe(ctx context.Context, path string) (string, error)
}

// Speaker turns text into a WhatsApp voice note (Ogg/Opus file).
type Speaker interface {
	SynthesizeVoiceNote(ctx context.Context, text string) (string, error)
}

// Speech speaks out loud at the PC (desktop voice mode).
type Speech interface {
	Say(text string)
	StopSpeaking()
}

// Desk is Mark's bar on the PC screen: tasks started there get their replies,
// progress, questions and approvals there instead of on WhatsApp.
type Desk interface {
	// Post shows a line. kind is mark, tool, ask, note or error; options are clickable
	// answers for an ask.
	Post(kind, text string, options []string)
	Busy(on bool)
}

// Turn origins: where the owner started the current task, and so where replies go.
const (
	originWhatsApp = "whatsapp"
	originDesktop  = "desktop" // spoken at the PC: replies are spoken and shown on the bar
	originBar      = "bar"     // typed in the bar: replies are shown on the bar
)

// Runner starts Claude Code session processes.
type Runner interface {
	Start(ctx context.Context, req claude.Request, onEvent func(claude.Event)) (claude.Process, error)
}

// Deps are the bridge's collaborators.
type Deps struct {
	Config    *config.Config
	Store     *store.Store
	Messenger Messenger
	Runner    Runner
	Log       *slog.Logger
	Style     string
	Policy    *policy.Policy
	TOTP      *totp.Verifier // nil when not enrolled: TOTP-level actions are blocked
	// TOTPPendingPath / TOTPKeyPath: a key created by `mark totp-setup` waits in the
	// pending file until the owner confirms it with /totp CODE.
	TOTPPendingPath string
	TOTPKeyPath     string
	Alerts          *alert.Notifier
	MCPConfig       string                    // empty disables Mark's MCP tools (tests)
	ExtraEnv        []string                  // e.g. git hooks
	Inbox           string                    // where the owner's media is saved; Claude may read it
	Transcriber     Transcriber               // nil: voice notes are not understood
	Speaker         Speaker                   // nil: no voice replies
	Speech          Speech                    // nil: no desktop voice
	Desk            Desk                      // nil: no bar; PC tasks reply on WhatsApp
	Show            func(target string) error // opens files/URLs on screen; nil: unavailable
	// Sticker converts a WhatsApp sticker for Claude (PNG; animated -> frame strip).
	Sticker func(ctx context.Context, path string) (out string, animated bool, err error)
	Vault   *secret.Vault // nil: no secrets
	// MCPConfigFor builds the --mcp-config (file path or JSON) for an account, with
	// warnings about connections that had to be skipped. Overrides MCPConfig.
	MCPConfigFor func(account string) (string, []string, error)
	// Delegates serves people in the agenda (nil: everyone but the owner is only
	// forwarded, as before). Catalog classifies their tools.
	Delegates Delegates
	Catalog   Catalog
	// Guard keeps Claude away from credentials and personal folders; HookSettings
	// installs it as a PreToolUse hook in every Claude process.
	Guard        *guard.Guard
	HookSettings string
	// PersonHook is the --settings of a person's session: Mark's hook checking
	// their permissions on every tool call (nil: HookSettings).
	PersonHook func(personID int64) string
	// GrantsEnv says who the owner is on GitHub and Vercel, to keep their personal
	// repos and projects theirs (nil: unknown, so those CLIs refuse everything).
	GrantsEnv func() grants.Env
	// Projects is the map of projects behind find_project (nil: no index).
	Projects ProjectIndex
	// Self changes and restarts Mark (nil: it can't).
	Self Self
}

const (
	keyPaused  = "paused"
	keyAccount = "account"
	keyProject = "project"
)

// Tools whose output comes from outside (web, mail, trackers): after Claude uses
// one, approvals carry a prompt-injection warning.
var externalContentRe = regexp.MustCompile(`(?i)^(WebFetch|WebSearch)$|^mcp__.*(gmail|mail|linear|sentry|github|slack|notion|drive|calendar)`)

type turn struct {
	origin       string
	started      time.Time
	runID        int64
	prompt       []string
	sentText     bool
	lastProgress time.Time
}

// Bridge is Mark's core.
type Bridge struct {
	terms     termHolder // the window's terminals, which WhatsApp can follow
	notesMu   sync.Mutex
	sessNotes map[int64][]string  // context for a session's next message (0: the owner's)
	envPastes map[int64]envPaste  // pasted .env values waiting for set_env (0: the owner's)
	codeOK    map[int64]time.Time // when each person last confirmed with their code (under dmu)
	reposMu   sync.Mutex
	repos     map[string]int // folderRepos' last count
	reposAt   time.Time
	Deps
	cfg       *config.Config
	root      context.Context
	pending   *pending.Registry
	startedAt time.Time
	sendMu    sync.Mutex // keeps outgoing messages in order

	mu         sync.Mutex
	paused     bool
	account    string
	project    string
	proc       claude.Process
	gen        int // bumps whenever proc is replaced; stale events are ignored
	busy       bool
	turn       *turn
	typing     *typing
	idle       *time.Timer
	rate       claude.RateLimit
	tainted    bool
	badCodes   int
	totpActive *totp.Verifier
	staleSeen  int
	change     *selfChange // to Mark itself, waiting for a restart (self.go)
	selfMu     sync.Mutex  // held while a new Mark is built

	// Sessions of people in the agenda (delegates.go).
	dmu   sync.Mutex
	dsess map[int64]*dsession
	dgen  int
	usage map[int64]*usage
	// Authenticators of people in the agenda (onboarding.go).
	pverif   map[int64]*totp.Verifier
	codeWait map[int64]chan string
}

// verifier is the active authenticator (nil until enrolled).
func (b *Bridge) verifier() *totp.Verifier {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.totpActive
}

// New restores persisted state (paused, account, project) and builds the bridge.
// ctx bounds every Claude process and outgoing message.
func New(ctx context.Context, d Deps) *Bridge {
	if d.Alerts == nil {
		d.Alerts = alert.New("", d.Log)
	}
	cfg := d.Config
	b := &Bridge{
		Deps:      d,
		cfg:       cfg,
		root:      ctx,
		pending:   pending.New(),
		startedAt: time.Now(),
		account:   cfg.Claude.DefaultAccount,
		project:   cfg.DefaultProject,
		typing:    newTyping(),
		dsess:     map[int64]*dsession{},
		usage:     map[int64]*usage{},
		pverif:    map[int64]*totp.Verifier{},
		codeWait:  map[int64]chan string{},
	}
	b.migrateGrants()
	b.fixPhones()
	if d.Delegates != nil {
		go b.sweepLoop()
	}
	if _, ok := d.Messenger.(PictureSource); ok {
		go b.avatarLoop()
	}
	go b.typingLoop()
	b.totpActive = d.TOTP
	if v, _ := d.Store.Get(keyPaused); v == "1" {
		b.paused = true
	}
	if v, _ := d.Store.Get(keyAccount); v != "" {
		if _, ok := cfg.Account(v); ok {
			b.account = v
		}
	}
	if v, _ := d.Store.Get(keyProject); v != "" {
		if _, ok := cfg.ProjectDir(v); ok {
			b.project = v
		}
	}
	return b
}

// Announce runs once WhatsApp is online. Mark doesn't message the owner on startup
// (it only speaks when spoken to); the startup shows in the console and in ntfy.
func (b *Bridge) Announce() {
	b.mu.Lock()
	paused := b.paused
	b.mu.Unlock()
	b.Log.Info("mark online", "paused", paused, "authenticator", b.verifier() != nil)
	b.Alerts.Send("Mark en línea", "Mark arrancó en la PC.", false)
}

// Close kills the running Claude processes (their sessions stay resumable).
func (b *Bridge) Close() {
	b.dropProc(true, "killed")
	b.stopAllDelegates("killed")
}

// submit sends a WhatsApp-originated message to Claude.
func (b *Bridge) submit(text string) { b.submitFrom(text, originWhatsApp) }

// submitFrom sends text to the live Claude process, starting or resuming it if needed.
// Mid-turn messages go straight in, so they steer the current task.
func (b *Bridge) submitFrom(text, origin string) {
	b.mu.Lock()
	if b.paused {
		b.mu.Unlock()
		b.out(origin, "error", "🔴 Estoy detenido. Envía /start para reanudar.")
		return
	}
	text = b.takeSessionNotes(0) + text
	var warnings []string
	if b.proc == nil {
		var err error
		if warnings, err = b.startProcLocked(); err != nil {
			b.mu.Unlock()
			b.Log.Error("start claude", "err", err)
			b.out(origin, "error", "⚠️ No pude iniciar Claude: "+claude.Truncate(err.Error(), 300))
			return
		}
	}
	if !b.busy {
		b.beginTurnLocked(origin)
	}
	b.turn.prompt = append(b.turn.prompt, text)
	if b.turn.runID != 0 {
		if err := b.Store.SetRunPrompt(b.turn.runID, strings.Join(b.turn.prompt, "\n\n")); err != nil {
			b.Log.Warn("save run prompt", "err", err)
		}
	}
	if b.idle != nil {
		b.idle.Stop()
		b.idle = nil
	}
	proc := b.proc
	b.mu.Unlock()

	if len(warnings) > 0 {
		b.out(origin, "note", "⚠️ Conexiones omitidas en esta sesión:\n"+strings.Join(warnings, "\n"))
	}
	if err := proc.Send(text); err != nil {
		b.Log.Error("send to claude", "err", err)
		b.out(origin, "error", "⚠️ No pude pasarle el mensaje a Claude: "+err.Error())
	}
}

func sessionKey(account, project string) string { return "session:" + account + ":" + project }

func (b *Bridge) startProcLocked() ([]string, error) {
	key := sessionKey(b.account, b.project)
	sessionID, _ := b.Store.Get(key)
	acc, _ := b.cfg.Account(b.account)
	req := claude.Request{
		SessionID:          sessionID,
		ConfigDir:          acc.ConfigDir,
		WorkDir:            b.projectDir(),
		AppendSystemPrompt: b.Style + prompts.Context(b.cfg.OwnerName, b.knownContacts()) + b.githubLogins() + prompts.Shipping(b.cfg.OwnerName, b.grantsEnv().Owner.GitHub, "") + prompts.TeamNotes(b.cfg.OwnerName, b.cfg.TeamNotes),
		AllowedTools:       b.cfg.Claude.AllowedTools,
		DisallowedTools:    []string{"AskUserQuestion"}, // replaced by mcp__mark__ask_user
		Model:              b.cfg.Claude.Model,
		ExtraEnv:           b.ExtraEnv,
		Settings:           b.HookSettings,
	}
	mcpConfig := b.MCPConfig
	var warnings []string
	if b.MCPConfigFor != nil {
		var err error
		if mcpConfig, warnings, err = b.MCPConfigFor(b.account); err != nil {
			return nil, fmt.Errorf("mcp config: %w", err)
		}
	}
	if mcpConfig != "" {
		req.MCPConfig = mcpConfig
		req.PermissionPromptTool = mcpserver.ApproveTool
		req.AllowedTools = append(append([]string{}, req.AllowedTools...), mcpserver.SafeTools...)
	}
	if b.Inbox != "" {
		req.AddDirs = []string{b.Inbox}
	}
	b.gen++
	gen := b.gen
	proc, err := b.Runner.Start(b.root, req, func(ev claude.Event) { b.onEvent(gen, key, ev) })
	if err != nil {
		return nil, err
	}
	b.proc = proc
	b.tainted = false
	b.Log.Info("claude session started", "account", b.account, "project", b.project, "resume", sessionID)
	go b.watch(gen, key, proc, sessionID != "")
	return warnings, nil
}

func (b *Bridge) beginTurnLocked(origin string) {
	sessionID, _ := b.Store.Get(sessionKey(b.account, b.project))
	runID, err := b.Store.StartRun(b.account, b.project, sessionID, "", origin)
	if err != nil {
		b.Log.Error("start run", "err", err)
	}
	b.busy = true
	b.turn = &turn{origin: origin, started: time.Now(), runID: runID, lastProgress: time.Now()}
	if b.local(origin) {
		b.Desk.Busy(true)
		return
	}
	b.typing.set(true)
}

// endTurnLocked clears the turn and returns it.
func (b *Bridge) endTurnLocked() *turn {
	t := b.turn
	b.busy = false
	b.turn = nil
	if t != nil && b.local(t.origin) {
		b.Desk.Busy(false)
	}
	b.typing.set(false)
	return t
}

func (b *Bridge) finishRun(t *turn, status, sessionID string, cost float64, errText string) {
	if t == nil || t.runID == 0 {
		return
	}
	if err := b.Store.FinishRun(t.runID, strings.Join(t.prompt, "\n\n"), status, sessionID, cost, errText); err != nil {
		b.Log.Error("finish run", "err", err)
	}
}

func (b *Bridge) onEvent(gen int, key string, ev claude.Event) {
	b.mu.Lock()
	if gen != b.gen {
		b.mu.Unlock()
		return
	}
	switch ev.Kind {
	case claude.EventInit:
		b.mu.Unlock()
		if ev.SessionID != "" {
			_ = b.Store.Set(key, ev.SessionID)
		}

	case claude.EventRateLimit:
		b.rate = ev.RateLimit
		b.mu.Unlock()

	case claude.EventTool:
		if externalContentRe.MatchString(ev.ToolName) {
			b.tainted = true
		}
		var runID int64
		progress := false
		origin := originWhatsApp
		if t := b.turn; t != nil {
			runID = t.runID
			origin = t.origin
			if b.local(origin) || time.Since(t.lastProgress) >= b.cfg.Chat.ProgressInterval {
				t.lastProgress = time.Now()
				progress = true
			}
		}
		b.mu.Unlock()
		if runID != 0 {
			_ = b.Store.LogTool(runID, ev.ToolName, ev.ToolInput)
		}
		if progress {
			b.out(origin, "tool", "⚙️ "+ev.ToolSummary)
		}

	case claude.EventText:
		origin := originWhatsApp
		if b.turn != nil {
			b.turn.sentText = true
			origin = b.turn.origin
		}
		b.mu.Unlock()
		b.deliver(origin, ev.Text)

	case claude.EventResult:
		t := b.endTurnLocked()
		b.armIdleLocked(gen)
		// Nothing can answer a question once its turn is over (Claude dropped the call),
		// and a stale one would swallow the next message as its answer. Done under the
		// lock so it can't reach a question from the next turn.
		dropped := b.pending.RejectOwner("el turno terminó")
		b.mu.Unlock()
		if dropped > 0 {
			b.Log.Warn("dropped questions left open by a finished turn", "count", dropped)
		}

		res := ev.Result
		if res.SessionID != "" {
			_ = b.Store.Set(key, res.SessionID)
		}
		status, errText := "ok", ""
		switch {
		case res.IsError:
			status, errText = "error", res.Text
			b.out(originOf(t), "error", "⚠️ "+orDefault(res.Text, "Claude terminó con error."))
		case t != nil && !t.sentText && strings.TrimSpace(res.Text) != "":
			b.deliver(t.origin, res.Text)
		case t != nil && !t.sentText:
			b.deliver(t.origin, "✅ Listo.")
		}
		b.finishRun(t, status, res.SessionID, res.CostUSD, errText)
		b.Log.Info("turn finished", "status", status, "duration", res.Duration.Round(time.Second), "cost_usd", res.CostUSD)

	default:
		b.mu.Unlock()
	}
}

// armIdleLocked closes the process after a quiet period; the session stays resumable.
func (b *Bridge) armIdleLocked(gen int) {
	if b.idle != nil {
		b.idle.Stop()
	}
	b.idle = time.AfterFunc(b.cfg.Chat.IdleTimeout, func() {
		b.mu.Lock()
		if b.gen != gen || b.busy || b.proc == nil {
			b.mu.Unlock()
			return
		}
		proc := b.proc
		b.gen++
		b.proc = nil
		b.idle = nil
		b.mu.Unlock()
		b.Log.Info("closing idle claude session")
		proc.Close()
	})
}

// watch handles a process that exits on its own (crash, bad resume).
func (b *Bridge) watch(gen int, key string, proc claude.Process, resumed bool) {
	<-proc.Done()
	err := proc.Err()
	b.mu.Lock()
	if gen != b.gen {
		b.mu.Unlock()
		return // replaced on purpose; whoever did it already cleaned up
	}
	b.gen++
	b.proc = nil
	if b.idle != nil {
		b.idle.Stop()
		b.idle = nil
	}
	t := b.endTurnLocked()
	b.mu.Unlock()
	b.pending.RejectOwner("Claude se cerró")

	switch {
	case errors.Is(err, claude.ErrSessionNotFound) && resumed:
		b.Log.Warn("stored session not found, starting a new one")
		_ = b.Store.Delete(key)
		b.finishRun(t, "error", "", 0, err.Error())
		if t != nil {
			for _, m := range t.prompt {
				b.submit(m)
			}
		}
	case t != nil:
		b.finishRun(t, "error", "", 0, errString(err))
		b.out(t.origin, "error", "⚠️ Claude se cerró a mitad de la tarea: "+claude.Truncate(errString(err), 300))
	case err != nil:
		b.Log.Warn("claude exited", "err", err)
	}
}

// dropProc stops the current process on purpose. kill=false closes it gracefully.
// It reports whether a turn was in progress.
func (b *Bridge) dropProc(kill bool, status string) bool {
	b.mu.Lock()
	proc := b.proc
	b.gen++
	b.proc = nil
	if b.idle != nil {
		b.idle.Stop()
		b.idle = nil
	}
	t := b.endTurnLocked()
	b.mu.Unlock()

	b.pending.RejectOwner("tarea cancelada")
	if proc != nil {
		if kill {
			proc.Kill()
		} else {
			proc.Close()
		}
	}
	b.finishRun(t, status, "", 0, "")
	return t != nil
}

// deliver sends Claude's text where the turn started: spoken at the PC, or WhatsApp.
func (b *Bridge) deliver(origin, text string) {
	if b.local(origin) {
		_ = b.Store.LogMessage("out", "[PC] "+text)
		b.Desk.Post("mark", text, nil)
		if origin == originDesktop && b.Speech != nil {
			b.Speech.Say(text)
		}
		return
	}
	if origin == originDesktop && b.Speech != nil {
		_ = b.Store.LogMessage("spoken", text)
		b.Speech.Say(text)
		return
	}
	b.reply(text)
}

// local reports whether replies for origin belong on the PC bar.
func (b *Bridge) local(origin string) bool {
	return b.Desk != nil && (origin == originDesktop || origin == originBar)
}

// out sends a status line where the task with that origin replies: the bar or WhatsApp.
func (b *Bridge) out(origin, kind, text string) {
	if b.local(origin) {
		_ = b.Store.LogMessage("out", "[PC] "+text)
		b.Desk.Post(kind, text, nil)
		return
	}
	b.reply(text)
}

// notify is out for the running turn.
func (b *Bridge) notify(kind, text string) { b.out(b.currentOrigin(), kind, text) }

func originOf(t *turn) string {
	if t == nil {
		return originWhatsApp
	}
	return t.origin
}

// currentOrigin is where the running turn started ("" when idle).
func (b *Bridge) currentOrigin() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.turn == nil {
		return ""
	}
	return b.turn.origin
}

// reply formats text as chat messages and sends them in order.
func (b *Bridge) reply(text string) {
	parts := chat.Split(chat.Format(text), b.cfg.Chat.MaxMessageChars, b.cfg.Chat.MaxMessages)
	b.sendMu.Lock()
	defer b.sendMu.Unlock()
	for i, part := range parts {
		if b.root.Err() != nil {
			return
		}
		if i > 0 {
			time.Sleep(400 * time.Millisecond)
		}
		if err := b.Messenger.Send(b.root, part); err != nil {
			b.Log.Error("send whatsapp message", "err", err)
			return
		}
		_ = b.Store.LogMessage("out", part)
	}
	b.typing.sent()
}

func orDefault(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

func errString(err error) string {
	if err == nil {
		return "terminó sin error"
	}
	return err.Error()
}

// addSessionNote leaves context for a session (person id, 0 for the owner's) that
// goes in front of its next message: what Mark did on its own, without a turn.
func (b *Bridge) addSessionNote(id int64, note string) {
	b.notesMu.Lock()
	defer b.notesMu.Unlock()
	if b.sessNotes == nil {
		b.sessNotes = map[int64][]string{}
	}
	b.sessNotes[id] = append(b.sessNotes[id], note)
}

func (b *Bridge) takeSessionNotes(id int64) string {
	b.notesMu.Lock()
	defer b.notesMu.Unlock()
	notes := b.sessNotes[id]
	delete(b.sessNotes, id)
	if len(notes) == 0 {
		return ""
	}
	return "[Mark, before this message: " + strings.Join(notes, " ") + "]\n\n"
}
