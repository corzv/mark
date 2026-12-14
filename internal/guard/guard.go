// Package guard keeps Claude away from the places on the PC that hold credentials
// and personal files, whatever the conversation says.
//
// It runs as a Claude Code PreToolUse hook (`mark hook pre-tool-use`), so it also
// covers the read-only tools that never ask for permission, and Mark's approval
// tool checks it again. Paths with keys and sessions (SSH, cloud CLIs, browser
// profiles, Windows credential stores, Mark's own data) are refused; personal
// folders (Documents, Downloads, Desktop…) need the owner's yes. Shell commands
// are matched by text, which is a best effort, not a sandbox.
package guard

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Verdict is the guard's answer.
type Verdict int

const (
	Pass  Verdict = iota
	Ask           // needs the owner
	Block         // never
)

// Result explains a verdict.
type Result struct {
	Verdict Verdict
	Reason  string
}

// Config is the guard's configuration (config.yaml guard:).
type Config struct {
	Disabled bool     `yaml:"disabled"`
	Deny     []string `yaml:"deny"` // extra paths refused (~ allowed)
	Ask      []string `yaml:"ask"`  // extra paths that need the owner
}

// Guard holds the resolved paths.
type Guard struct {
	Home    string
	deny    []string // absolute, normalized
	ask     []string
	allow   []string // exceptions inside denied/asked paths (inbox, projects)
	frags   []string // command fragments that are always refused
	enabled bool
}

// DefaultDeny are home-relative paths that hold credentials or sessions.
var DefaultDeny = []string{
	".ssh", ".gnupg", ".aws", ".azure", ".kube", ".docker/config.json", ".git-credentials", ".netrc",
	".npmrc", ".pypirc", ".config/gh", ".config/gcloud", ".claude/.credentials.json", ".claude.json",
	"AppData/Roaming/GitHub CLI", "AppData/Roaming/gcloud",
	"AppData/Local/Google/Chrome/User Data", "AppData/Local/Microsoft/Edge/User Data",
	"AppData/Local/BraveSoftware", "AppData/Roaming/Mozilla", "AppData/Roaming/Opera Software",
	"AppData/Roaming/Microsoft/Protect", "AppData/Roaming/Microsoft/Credentials",
	"AppData/Local/Microsoft/Credentials", "AppData/Roaming/Microsoft/Vault", "AppData/Local/Microsoft/Vault",
	"AppData/Roaming/WhatsApp", "AppData/Local/Packages/5319275A.WhatsAppDesktop_cv1g1gvanyjgm",
	"AppData/Roaming/Telegram Desktop", "AppData/Roaming/Signal",
}

// DefaultAsk are home-relative personal folders.
var DefaultAsk = []string{"Documents", "Downloads", "Desktop", "Pictures", "Videos", "Music", "OneDrive"}

// Fragments refused anywhere in a shell command.
var commandFragments = []string{
	"/.ssh/", "/.ssh ", "id_rsa", "id_ed25519", "id_ecdsa", ".git-credentials", ".credentials.json",
	"/microsoft/protect", "/microsoft/credentials", "/microsoft/vault", "/user data/default/login data",
	"cmdkey /list", "vaultcmd", ".claude.json", "gh auth token", "gh auth status -t", "gh auth status --show-token",
}

// New builds a guard. dataDir is Mark's directory (refused, except inbox, which
// holds what the owner sent); allowed are extra roots that are always fine (projects).
func New(cfg Config, home, dataDir, inbox string, allowed []string) *Guard {
	g := &Guard{Home: home, enabled: !cfg.Disabled, frags: commandFragments}
	resolve := func(p string) string {
		if p == "~" {
			return norm(home)
		}
		if rest, ok := strings.CutPrefix(p, "~/"); ok {
			p = rest
		} else if rest, ok := strings.CutPrefix(p, `~\`); ok {
			p = rest
		}
		if !filepath.IsAbs(p) && !strings.HasPrefix(p, "/") {
			p = filepath.Join(home, p)
		}
		return norm(p)
	}
	for _, p := range append(append([]string{}, DefaultDeny...), cfg.Deny...) {
		g.deny = append(g.deny, resolve(p))
	}
	if dataDir != "" {
		g.deny = append(g.deny, norm(dataDir))
	}
	for _, p := range append(append([]string{}, DefaultAsk...), cfg.Ask...) {
		g.ask = append(g.ask, resolve(p))
	}
	if inbox != "" {
		g.allow = append(g.allow, norm(inbox))
	}
	for _, p := range allowed {
		if p != "" {
			g.allow = append(g.allow, norm(p))
		}
	}
	return g
}

// norm makes a path comparable: absolute, forward slashes, lowercase (Windows).
func norm(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	p = strings.ToLower(filepath.ToSlash(filepath.Clean(p)))
	return strings.TrimSuffix(p, "/")
}

func under(p, root string) bool { return p == root || strings.HasPrefix(p, root+"/") }

// CheckPath classifies one path.
func (g *Guard) CheckPath(path, cwd string) Result {
	if !g.enabled || strings.TrimSpace(path) == "" {
		return Result{}
	}
	if !filepath.IsAbs(path) && cwd != "" {
		path = filepath.Join(cwd, path)
	}
	p := norm(path)
	// Claude Code logins, wherever an account keeps them (an account added from the window included).
	if base := filepath.Base(filepath.FromSlash(p)); base == ".credentials.json" || base == ".claude.json" {
		return Result{Block, "sesión de una cuenta de Claude: " + path}
	}
	for _, a := range g.allow {
		if under(p, a) {
			// An allowed root never unlocks credentials kept inside it (.ssh in a project is odd, but still refused).
			for _, d := range g.deny {
				if under(p, d) && len(d) > len(a) {
					return Result{Block, "ruta con credenciales: " + path}
				}
			}
			return Result{}
		}
	}
	for _, d := range g.deny {
		if under(p, d) {
			return Result{Block, "ruta con credenciales o datos de Mark: " + path}
		}
	}
	for _, a := range g.ask {
		if under(p, a) {
			return Result{Ask, "carpeta personal: " + path}
		}
	}
	return Result{}
}

var homeVars = regexp.MustCompile(`(?i)\$env:userprofile|%userprofile%|\$\{?home\}?|\$env:home`)

// CheckCommand looks for guarded paths in a shell command's text.
func (g *Guard) CheckCommand(cmd string) Result {
	if !g.enabled || strings.TrimSpace(cmd) == "" {
		return Result{}
	}
	c := strings.ToLower(strings.ReplaceAll(cmd, `\`, "/"))
	c = homeVars.ReplaceAllString(c, "~")
	home := norm(g.Home)
	c = strings.ReplaceAll(c, home, "~")
	for _, f := range g.frags {
		if strings.Contains(c+" ", f) {
			return Result{Block, "el comando toca credenciales (" + strings.TrimSpace(f) + ")"}
		}
	}
	mentions := func(root string) bool {
		rel, ok := strings.CutPrefix(root, home+"/")
		if !ok {
			return strings.Contains(c, root)
		}
		for _, form := range []string{"~/" + rel, "~/\"" + rel, "~/'" + rel} {
			i := strings.Index(c, form)
			for i >= 0 {
				end := i + len(form)
				if end == len(c) || strings.ContainsRune("/ \"';|&)", rune(c[end])) {
					return true
				}
				next := strings.Index(c[end:], form)
				if next < 0 {
					break
				}
				i = end + next
			}
		}
		return false
	}
	for _, d := range g.deny {
		if mentions(d) && !g.mentionsAllowedInside(c, d) {
			return Result{Block, "el comando toca una ruta protegida"}
		}
	}
	for _, a := range g.ask {
		if mentions(a) && !g.mentionsAllowedInside(c, a) {
			return Result{Ask, "el comando toca una carpeta personal"}
		}
	}
	return Result{}
}

// mentionsAllowedInside reports whether every mention of root in c is really a
// mention of an allowed path inside it (e.g. Mark's inbox inside its data dir).
func (g *Guard) mentionsAllowedInside(c, root string) bool {
	home := norm(g.Home)
	tilde := func(p string) string {
		if rel, ok := strings.CutPrefix(p, home+"/"); ok {
			return "~/" + rel
		}
		return p
	}
	r := tilde(root)
	stripped := c
	for _, a := range g.allow {
		if under(a, root) && a != root {
			stripped = strings.ReplaceAll(stripped, tilde(a), "")
		}
	}
	return !strings.Contains(stripped, r)
}

// pathKeys are the input fields of built-in tools that hold paths.
var pathKeys = []string{"file_path", "notebook_path", "path", "cwd", "directory"}

// Check classifies a tool call. MCP tools are only checked for path-like fields.
func (g *Guard) Check(tool string, input map[string]any, cwd string) Result {
	worst := Result{}
	take := func(r Result) {
		if r.Verdict > worst.Verdict {
			worst = r
		}
	}
	str := func(k string) string { s, _ := input[k].(string); return s }
	switch tool {
	case "Bash", "PowerShell":
		take(g.CheckCommand(str("command")))
	case "Glob":
		take(g.CheckPath(str("path"), cwd))
		if p := str("pattern"); filepath.IsAbs(p) || strings.HasPrefix(p, "~") {
			take(g.CheckPath(globRoot(p, g.Home), cwd))
		}
	default:
		for _, k := range pathKeys {
			take(g.CheckPath(str(k), cwd))
		}
	}
	return worst
}

// globRoot is the fixed directory part of a glob pattern.
func globRoot(p, home string) string {
	if rest, ok := strings.CutPrefix(p, "~"); ok {
		p = home + rest
	}
	p = filepath.ToSlash(p)
	if i := strings.IndexAny(p, "*?[{"); i >= 0 {
		p = p[:i]
	}
	return p
}

// HookInput is what Claude Code sends a PreToolUse hook.
type HookInput struct {
	ToolName  string         `json:"tool_name"`
	ToolInput map[string]any `json:"tool_input"`
	Cwd       string         `json:"cwd"`
}

// RunHook reads a PreToolUse event and writes the decision. Errors fail closed for
// tools that touch paths.
func (g *Guard) RunHook(in io.Reader, out io.Writer) error {
	var ev HookInput
	if err := json.NewDecoder(io.LimitReader(in, 8<<20)).Decode(&ev); err != nil {
		return writeDecision(out, "deny", "Mark's guard could not read the tool call: "+err.Error())
	}
	r := g.Check(ev.ToolName, ev.ToolInput, ev.Cwd)
	switch r.Verdict {
	case Block:
		return writeDecision(out, "deny", "Blocked by Mark's guard: "+r.Reason+". This path is off limits; do not try another way, tell the user.")
	case Ask:
		return writeDecision(out, "ask", "Mark's guard: "+r.Reason)
	}
	return nil
}

func writeDecision(out io.Writer, decision, reason string) error {
	return json.NewEncoder(out).Encode(map[string]any{
		"hookSpecificOutput": map[string]any{
			"hookEventName":            "PreToolUse",
			"permissionDecision":       decision,
			"permissionDecisionReason": reason,
		},
	})
}

// HookSettings is the --settings JSON that installs the hook for one Claude process.
func HookSettings(exe string, args ...string) string {
	cmd := fmt.Sprintf("%q", filepath.ToSlash(exe))
	for _, a := range args {
		cmd += " " + fmt.Sprintf("%q", filepath.ToSlash(a))
	}
	raw, _ := json.Marshal(map[string]any{
		"hooks": map[string]any{
			"PreToolUse": []any{map[string]any{
				"matcher": "*",
				"hooks":   []any{map[string]any{"type": "command", "command": cmd, "timeout": 10}},
			}},
		},
	})
	return string(raw)
}

// Exe returns Mark's own executable, for the hook command.
func Exe() (string, error) {
	p, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(p)
}
