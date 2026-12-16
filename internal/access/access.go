// Package access classifies what a tool does to the world (read, write or
// critical) from its MCP annotations and its name. Package grants uses it to set
// the level of a call made for someone in the agenda.
package access

import (
	"strings"
	"unicode"
)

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

// AtLeast reports whether e is at least as strong as min.
func AtLeast(e, min Effect) bool { return effectRank[e] >= effectRank[min] }

// Words splits a tool name into lowercase words (create_pull_request → create, pull, request).
func Words(name string) []string { return words(name) }
