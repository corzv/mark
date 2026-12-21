package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"mark/internal/bridge"
	"mark/internal/claude"
	"mark/internal/config"
	"mark/internal/term"
	"mark/internal/ui"
)

// claudeTerminals opens Claude Code, the interactive one, in a terminal of the
// window: on the bridge's current account unless another is asked for, with
// Mark's guard hook, and with a session id Mark knows from the start so it can
// follow the session's transcript (and WhatsApp can take it over).
type claudeTerminals struct {
	cfg      *config.Config
	terms    *term.Manager
	runner   *claude.Runner
	br       *bridge.Bridge
	settings string   // --settings: Mark's hooks
	gitEnv   []string // the git hooks that strip AI attribution from commits
	log      *slog.Logger
}

func (c *claudeTerminals) open(spec term.Spec) (*term.Session, error) {
	account := spec.Account
	if account == "" && c.br != nil {
		account = c.br.Snapshot().Account
	}
	acc, ok := c.cfg.Account(account)
	if account != "" && !ok {
		return nil, fmt.Errorf("unknown Claude account %q", account)
	}
	args := []string{c.runner.Path()}
	id := spec.Claude
	if id != "" {
		args = append(args, "--resume", id)
	} else {
		id = newUUID()
		args = append(args, "--session-id", id)
	}
	if c.settings != "" {
		args = append(args, "--settings", c.settings)
	}
	env := append(claude.Env(acc.ConfigDir), c.gitEnv...)
	title := "claude"
	if account != "" {
		title += " (" + account + ")"
	}
	return c.terms.Create(term.Spec{Kind: "claude", Argv: args, Cwd: spec.Cwd, Title: title, Env: env,
		Cols: spec.Cols, Rows: spec.Rows, Claude: id, Account: account})
}

// newUUID is a random (version 4) UUID, the form Claude Code wants for --session-id.
func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// terminalHookSettings is the --settings of Claude Code in a terminal: Mark's
// guard before every tool, and `mark hook terminal` for SessionStart (so Mark
// follows /clear and /resume), PreToolUse and PermissionRequest (while WhatsApp
// follows the terminal, Mark's policy judges every tool and asks there; at the
// desk the hook answers nothing and Claude Code works as usual). approval is how
// long the owner has to answer.
func terminalHookSettings(exe string, hookArgs []string, approval time.Duration) string {
	return hookSettings(exe, hookArgs, approval, true)
}

// shellClaudeSettings is the --settings Mark's shells give the claude you type
// yourself: only `mark hook terminal`, so Mark knows the session (WhatsApp can
// then follow it) and, while WhatsApp follows, judges tools as for its own.
// Without the guard: your own Claude works as it always did.
func shellClaudeSettings(exe string, hookArgs []string, approval time.Duration) string {
	return hookSettings(exe, hookArgs, approval, false)
}

func hookSettings(exe string, hookArgs []string, approval time.Duration, guard bool) string {
	command := func(args ...string) string {
		cmd := fmt.Sprintf("%q", filepath.ToSlash(exe))
		for _, a := range append(append([]string(nil), hookArgs...), args...) {
			cmd += " " + fmt.Sprintf("%q", filepath.ToSlash(a))
		}
		return cmd
	}
	hook := func(cmd string, timeout int) []any {
		return []any{map[string]any{"type": "command", "command": cmd, "timeout": timeout}}
	}
	terminal := command("terminal")
	pre := []any{map[string]any{"matcher": "*", "hooks": hook(terminal, int(approval.Seconds())+60)}}
	if guard {
		pre = append([]any{map[string]any{"matcher": "*", "hooks": hook(command("pre-tool-use"), 10)}}, pre...)
	}
	raw, _ := json.Marshal(map[string]any{"statusLine": map[string]any{"type": "command", "command": command("status"), "padding": 0}, "hooks": map[string]any{
		"PreToolUse":        pre,
		"SessionStart":      []any{map[string]any{"hooks": hook(terminal, 10)}},
		"PermissionRequest": []any{map[string]any{"matcher": "*", "hooks": hook(terminal, int(approval.Seconds())+60)}},
	}})
	return string(raw)
}

// runTerminalHook is `mark hook terminal`, run by Claude Code inside one of Mark's
// terminals: it hands the hook to the running Mark and prints its answer. When
// anything is missing it prints nothing, and Claude Code goes on as without it.
// runStatusHook is `mark hook status`, Claude Code's status line in Mark's
// terminals: it hands Claude's status (model, context, the account's 5 h and
// weekly use, cost…) to Mark's status bar and prints nothing, so Claude Code
// looks as it always did.
func runStatusHook(configPath string) {
	id := os.Getenv("MARK_TERMINAL")
	if id == "" {
		return
	}
	cfg, err := loadConfig(configPath)
	if err != nil {
		return
	}
	info, err := ui.ReadInfo(cfg.DataDir)
	if err != nil {
		return
	}
	body, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
	if err != nil || len(body) == 0 {
		return
	}
	req, err := http.NewRequest(http.MethodPost, info.URL+"/api/hook/status?id="+url.QueryEscape(id), bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+info.Token)
	req.Header.Set("X-Mark", "1")
	req.Header.Set("Content-Type", "application/json")
	c := &http.Client{Timeout: 2 * time.Second}
	if resp, err := c.Do(req); err == nil {
		resp.Body.Close()
	}
}

func runTerminalHook(configPath string) {
	id := os.Getenv("MARK_TERMINAL")
	if id == "" {
		return
	}
	cfg, err := loadConfig(configPath)
	if err != nil {
		return
	}
	info, err := ui.ReadInfo(cfg.DataDir)
	if err != nil {
		return
	}
	body, err := io.ReadAll(io.LimitReader(os.Stdin, 8<<20))
	if err != nil {
		return
	}
	req, err := http.NewRequest(http.MethodPost, info.URL+"/api/hook/terminal?id="+url.QueryEscape(id), bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+info.Token)
	req.Header.Set("X-Mark", "1")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req) // no timeout: the owner may take minutes; Claude Code's hook timeout bounds it
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return
	}
	_, _ = io.Copy(os.Stdout, io.LimitReader(resp.Body, 1<<20))
}
