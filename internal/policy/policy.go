// Package policy decides which tool calls run freely and which need the owner:
// a plain "yes" (ask) or an authenticator code (totp).
package policy

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Level is how much confirmation a tool call needs.
type Level string

const (
	Allow Level = "allow"
	Ask   Level = "ask"
	TOTP  Level = "totp"
	Deny  Level = "deny"
)

// Rule matches a tool (regex on its name) and optionally its input (regex on the subject:
// the command for shells, the path for file tools, compact JSON otherwise).
type Rule struct {
	Tool   string `yaml:"tool"`
	Match  string `yaml:"match"`
	Level  Level  `yaml:"level"`
	Reason string `yaml:"reason"`

	toolRe  *regexp.Regexp
	matchRe *regexp.Regexp
}

// Decision is the outcome for one tool call.
type Decision struct {
	Level  Level
	Reason string
}

// Policy evaluates rules in order: user rules, then built-ins, then the default level.
type Policy struct {
	rules []Rule
	def   Level
}

const shells = `^(Bash|PowerShell)$`

// Builtins guard destructive and production-facing actions.
var Builtins = []Rule{
	{Tool: shells, Level: TOTP, Reason: "comando destructivo o a producción", Match: strings.Join([]string{
		`\brm\s+(-[a-z]*r[a-z]*|--recursive)\b`,
		`\bremove-item\b[^|;&\n]*-recurse`,
		`\brmdir\s+/s\b`, `\brd\s+/s\b`, `\bdel\s+/[sq]\b`, `\bformat\s+[a-z]:`,
		`\bgit\s+push\b[^|;&\n]*(--force|\s-f\b|--delete|\s:\S)`,
		`\bgit\s+reset\s+--hard\b`, `\bgit\s+clean\s+-[a-z]*f`,
		`\b(drop|truncate)\s+(table|database|schema)\b`,
		`\bsupabase\s+(db\s+reset|projects\s+delete)\b`,
		`\bvercel\b[^|;&\n]*--prod\b`, `\bvercel\s+(rm|remove)\b`,
		`\brailway\s+(down|delete)\b`, `\bgh\s+repo\s+delete\b`,
		`\b(npm|pnpm|yarn|bun)\s+publish\b`,
	}, "|")},
	// Mark installs itself through update_mark, which shows what goes in; the
	// same by hand asks for the same.
	{Tool: shells, Level: TOTP, Reason: "reemplaza a Mark", Match: strings.Join([]string{
		`(^|[;&|]\s*|[/\\])mark(\.exe)?["']?\s+update\b`,
		`(^|[;&|]\s*|-file\s+|\b(pwsh|powershell)(\.exe)?["']?\s+)["']?[^\s"';|]*(scripts[/\\]install|stop-mark)\.ps1`,
	}, "|")},
	{Tool: `^mcp__mark__update_mark$`, Level: TOTP, Reason: "reemplaza a Mark"},
	{Tool: `^mcp__mark__set_config$`, Level: Ask, Reason: "cambia la configuración de Mark"},
	// Merging a PR is free for the owner (asking Mark to merge is the order); people in
	// the agenda still confirm merges with their own code (grants).
	{Tool: shells, Match: `\bgit\s+push\b`, Level: Ask, Reason: "publica cambios"},
	{Tool: `^mcp__.*supabase.*__execute_sql$`, Match: `\b(drop|delete|truncate|alter|update|insert|grant|revoke|create)\b`, Level: TOTP, Reason: "SQL que modifica la base"},
	{Tool: `^mcp__.*supabase.*__(apply_migration|reset_branch|merge_branch|pause_project|restore_project|create_project|create_branch)$`, Level: TOTP, Reason: "operación de Supabase"},
	{Tool: `^mcp__.*__(delete|remove|destroy|drop)\w*$`, Level: TOTP, Reason: "borra recursos"},
	{Tool: `^mcp__.*(gmail|mail).*__(send|reply|forward)\w*$`, Level: Ask, Reason: "envía un correo"},
	{Tool: `^mcp__mark__send_message$`, Level: Ask, Reason: "escribe a otra persona"},
	{Tool: `^mcp__.*__\w*(send|post|reply)_?\w*(message|email|mail|comment|dm)\w*$`, Level: Ask, Reason: "escribe a otra persona"},
	{Tool: `^mcp__.*__deploy\w*$`, Level: Ask, Reason: "deploy"},
}

// New compiles user rules (first) and the built-ins.
func New(userRules []Rule, def Level) (*Policy, error) {
	if def == "" {
		def = Allow
	}
	if !valid(def) {
		return nil, fmt.Errorf("policy: invalid default level %q", def)
	}
	all := append(append([]Rule{}, userRules...), Builtins...)
	for i := range all {
		r := &all[i]
		if !valid(r.Level) {
			return nil, fmt.Errorf("policy rule %d: invalid level %q", i, r.Level)
		}
		var err error
		// Tool names vary in case across MCP servers (mcp__claude_ai_Gmail__…).
		if r.toolRe, err = regexp.Compile(`(?i)` + r.Tool); err != nil {
			return nil, fmt.Errorf("policy rule %d tool: %w", i, err)
		}
		if r.Match != "" {
			if r.matchRe, err = regexp.Compile(`(?is)` + r.Match); err != nil {
				return nil, fmt.Errorf("policy rule %d match: %w", i, err)
			}
		}
	}
	return &Policy{rules: all, def: def}, nil
}

func valid(l Level) bool { return l == Allow || l == Ask || l == TOTP || l == Deny }

// Evaluate returns the level for a tool call made while working in projectDir.
func (p *Policy) Evaluate(tool string, input map[string]any, projectDir string) Decision {
	subject := Subject(tool, input)
	d := Decision{Level: p.def}
	for _, r := range p.rules {
		if r.toolRe.MatchString(tool) && (r.matchRe == nil || r.matchRe.MatchString(subject)) {
			d = Decision{Level: r.Level, Reason: r.Reason}
			break
		}
	}
	if d.Level == Allow && isFileWrite(tool) && !insideAny(subject, projectDir, os.TempDir()) {
		d = Decision{Level: Ask, Reason: "escribe fuera del proyecto"}
	}
	return d
}

// Subject is the part of the input rules match against.
func Subject(tool string, input map[string]any) string {
	str := func(k string) string { s, _ := input[k].(string); return s }
	switch {
	case tool == "Bash" || tool == "PowerShell":
		return str("command")
	case isFileWrite(tool) || tool == "Read":
		if p := str("file_path"); p != "" {
			return p
		}
		return str("notebook_path")
	}
	raw, _ := json.Marshal(input)
	return string(raw)
}

func isFileWrite(tool string) bool {
	switch tool {
	case "Write", "Edit", "MultiEdit", "NotebookEdit":
		return true
	}
	return false
}

func insideAny(path string, roots ...string) bool {
	if path == "" {
		return true
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	for _, root := range roots {
		if root == "" {
			continue
		}
		r, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(r, abs)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}
