// Package access decides what people other than the owner may do through Mark.
//
// It works on roles and kinds of action instead of one rule per person and tool:
// every tool is classified once (read, write or critical) from its MCP annotations
// and its name, and each role says what happens for each class: run it, run it and
// tell the owner, ask the owner, ask for the owner's authenticator code, or refuse.
// The owner's own rules (policy) still apply on top, so a delegate never gets less
// scrutiny than the owner would.
package access

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"mark/internal/policy"
)

// Level is what happens when a delegate's tool call matches.
type Level string

const (
	Allow  Level = "allow"  // run it
	Notify Level = "notify" // run it and tell the owner
	Owner  Level = "owner"  // the owner answers yes or no
	TOTP   Level = "totp"   // the owner answers with the authenticator code
	Deny   Level = "deny"   // never
)

var rank = map[Level]int{Allow: 0, Notify: 1, Owner: 2, TOTP: 3, Deny: 4}

// Valid reports whether l is a known level.
func (l Level) Valid() bool { _, ok := rank[l]; return ok }

// Stricter returns the stricter of two levels.
func Stricter(a, b Level) Level {
	if rank[b] > rank[a] {
		return b
	}
	return a
}

// Effect is what a tool does to the world.
type Effect string

const (
	Read     Effect = "read"     // only looks
	Write    Effect = "write"    // changes something that can be undone
	Critical Effect = "critical" // deletes, deploys, merges, publishes…
)

var effectRank = map[Effect]int{Read: 0, Write: 1, Critical: 2}

// Attrs are a tool's MCP annotations. Annotated is false when the server sent none.
type Attrs struct {
	Annotated   bool
	ReadOnly    bool
	Destructive *bool // MCP default when absent: true (only meaningful if not read-only)
	Idempotent  bool
	OpenWorld   *bool
	Title       string
}

var (
	readVerbs = set("get", "list", "search", "read", "fetch", "find", "query", "describe", "show", "view",
		"count", "check", "inspect", "lookup", "browse", "download", "export", "status", "whoami", "me", "info", "preview")
	criticalVerbs = set("delete", "remove", "drop", "destroy", "purge", "revoke", "reset", "truncate", "wipe", "erase",
		"deploy", "merge", "publish", "release", "promote", "rollback", "transfer", "pause", "restore", "rotate", "ban", "kill")
)

func set(words ...string) map[string]bool {
	m := make(map[string]bool, len(words))
	for _, w := range words {
		m[w] = true
	}
	return m
}

// words splits a tool name into lowercase words: create_pull_request, getUser, list-issues.
func words(name string) []string {
	var out []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, strings.ToLower(cur.String()))
			cur.Reset()
		}
	}
	runes := []rune(name)
	for i, r := range runes {
		switch {
		case r == '_' || r == '-' || r == '.' || r == ' ':
			flush()
		case unicode.IsUpper(r) && i > 0 && unicode.IsLower(runes[i-1]):
			flush()
			cur.WriteRune(r)
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return out
}

// NameEffect guesses the effect from the tool's name alone.
func NameEffect(tool string) Effect {
	ws := words(ToolName(tool))
	for _, w := range ws {
		if criticalVerbs[w] {
			return Critical
		}
	}
	if len(ws) > 0 && readVerbs[ws[0]] {
		return Read
	}
	return Write
}

// Classify combines annotations and the name. A critical-sounding name always wins,
// so a server that labels delete_project read-only can't make it look harmless.
func Classify(tool string, a Attrs) Effect {
	byName := NameEffect(tool)
	if !a.Annotated {
		return byName
	}
	var e Effect
	switch {
	case a.ReadOnly:
		e = Read
	case a.Destructive != nil && *a.Destructive:
		e = Critical
	case a.Destructive != nil:
		e = Write
	default: // annotated, not read-only, destructiveness unknown: trust the name, but not as a read
		e = byName
		if e == Read {
			e = Write
		}
	}
	if byName == Critical {
		return Critical
	}
	return e
}

// Connection returns the MCP server name of a tool (mcp__<server>__<tool>), or "".
func Connection(tool string) string {
	rest, ok := strings.CutPrefix(tool, "mcp__")
	if !ok {
		return ""
	}
	conn, _, ok := strings.Cut(rest, "__")
	if !ok {
		return ""
	}
	return conn
}

// ToolName is the part after mcp__<server>__ (the whole name for built-in tools).
func ToolName(tool string) string {
	rest, ok := strings.CutPrefix(tool, "mcp__")
	if !ok {
		return tool
	}
	if _, name, ok := strings.Cut(rest, "__"); ok {
		return name
	}
	return rest
}

// Override sets the level for some tools of a role, whatever their class.
type Override struct {
	Tool   string `yaml:"tool"`   // regex on the full tool name (mcp__server__tool)
	Match  string `yaml:"match"`  // optional regex on the input (compact JSON)
	Level  Level  `yaml:"level"`  // allow | notify | owner | totp | deny
	Reason string `yaml:"reason"` // shown to the owner

	toolRe, matchRe *regexp.Regexp
}

// Role is what a group of people may do.
type Role struct {
	Description string `yaml:"description"`
	// Connections are the MCP servers (names from connections:) this role can use.
	// Nothing else exists for them: no files, no shell, no mail, no secrets.
	Connections []string   `yaml:"connections"`
	Read        Level      `yaml:"read"`     // default allow
	Write       Level      `yaml:"write"`    // default owner
	Critical    Level      `yaml:"critical"` // default totp
	Tools       []Override `yaml:"tools"`    // evaluated first
	// MaxActionsPerHour suspends the person when exceeded (writes and critical
	// actions asked for, approved or not). Default 30.
	MaxActionsPerHour int `yaml:"max_actions_per_hour"`
}

// Prepare fills defaults and compiles the overrides.
func (r *Role) Prepare(name string) error {
	if r.Read == "" {
		r.Read = Allow
	}
	if r.Write == "" {
		r.Write = Owner
	}
	if r.Critical == "" {
		r.Critical = TOTP
	}
	if r.MaxActionsPerHour <= 0 {
		r.MaxActionsPerHour = 30
	}
	for _, l := range []Level{r.Read, r.Write, r.Critical} {
		if !l.Valid() {
			return fmt.Errorf("role %q: invalid level %q (allow, notify, owner, totp, deny)", name, l)
		}
	}
	if len(r.Connections) == 0 {
		return fmt.Errorf("role %q: list at least one connection", name)
	}
	for i := range r.Tools {
		o := &r.Tools[i]
		if !o.Level.Valid() {
			return fmt.Errorf("role %q tool rule %d: invalid level %q", name, i, o.Level)
		}
		var err error
		if o.toolRe, err = regexp.Compile(`(?i)` + o.Tool); err != nil {
			return fmt.Errorf("role %q tool rule %d: %w", name, i, err)
		}
		if o.Match != "" {
			if o.matchRe, err = regexp.Compile(`(?is)` + o.Match); err != nil {
				return fmt.Errorf("role %q tool rule %d match: %w", name, i, err)
			}
		}
	}
	return nil
}

// Uses reports whether the role may reach a connection at all.
func (r *Role) Uses(conn string) bool { return slices.Contains(r.Connections, conn) }

// Decision is the outcome for one tool call.
type Decision struct {
	Level  Level
	Effect Effect
	Reason string
}

// Request is one tool call by a delegate.
type Request struct {
	Tool  string
	Input map[string]any
	Attrs Attrs
	// OwnerRule is what the owner's own policy says about this call.
	OwnerRule policy.Decision
	// Cut reports connections the owner switched off.
	Cut func(conn string) bool
}

// Decide applies a role to a tool call.
func (r *Role) Decide(q Request) Decision {
	conn := Connection(q.Tool)
	switch {
	case conn == "" || conn == "mark":
		return Decision{Level: Deny, Effect: Critical, Reason: "herramienta fuera de su rol"}
	case !r.Uses(conn):
		return Decision{Level: Deny, Effect: Critical, Reason: "conexión " + conn + " fuera de su rol"}
	case q.Cut != nil && q.Cut(conn):
		return Decision{Level: Deny, Effect: Critical, Reason: "conexión " + conn + " cortada"}
	}
	effect := Classify(q.Tool, q.Attrs)

	subject := policy.Subject(q.Tool, q.Input)
	for _, o := range r.Tools {
		if o.toolRe.MatchString(q.Tool) && (o.matchRe == nil || o.matchRe.MatchString(subject)) {
			return Decision{Level: o.Level, Effect: effect, Reason: orDefault(o.Reason, "regla del rol")}
		}
	}

	d := Decision{Effect: effect}
	switch effect {
	case Read:
		d.Level, d.Reason = r.Read, "lectura"
	case Write:
		d.Level, d.Reason = r.Write, "modifica datos"
	default:
		d.Level, d.Reason = r.Critical, "acción crítica"
	}
	// The owner's own rules: never less scrutiny than the owner gets.
	var fromOwner Level
	switch q.OwnerRule.Level {
	case policy.Ask:
		fromOwner = Owner
	case policy.TOTP:
		fromOwner = TOTP
	case policy.Deny:
		fromOwner = Deny
	}
	if fromOwner != "" && rank[fromOwner] > rank[d.Level] {
		d.Level, d.Reason = fromOwner, orDefault(q.OwnerRule.Reason, d.Reason)
	}
	return d
}

// AtLeast reports whether e is at least as strong as min.
func AtLeast(e, min Effect) bool { return effectRank[e] >= effectRank[min] }

func orDefault(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}
