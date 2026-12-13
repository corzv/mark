// Package connections builds the per-account MCP configuration Claude Code gets:
// Mark's own server plus the owner's integrations (GitHub, Vercel, Supabase…), each
// possibly configured once per account, with ${secret:name} placeholders filled
// from the encrypted vault.
package connections

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
)

// Connection is one MCP server. Name becomes the tool prefix: mcp__<name>__<tool>.
type Connection struct {
	Name     string            `yaml:"name"`
	Accounts []string          `yaml:"accounts"` // Claude accounts that get it; empty = all
	Type     string            `yaml:"type"`     // http | sse | stdio
	URL      string            `yaml:"url"`
	Headers  map[string]string `yaml:"headers"`
	Command  string            `yaml:"command"`
	Args     []string          `yaml:"args"`
	Env      map[string]string `yaml:"env"`
}

// Secrets resolves ${secret:name} placeholders.
type Secrets interface {
	Get(name string) (string, error)
}

var (
	nameRe   = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,40}$`)
	secretRe = regexp.MustCompile(`\$\{secret:([a-zA-Z0-9_.-]+)\}`)
)

// Validate checks names, types and duplicates.
func Validate(conns []Connection) error {
	seen := map[string]bool{"mark": true}
	for _, c := range conns {
		if !nameRe.MatchString(c.Name) {
			return fmt.Errorf("connection %q: name must be letters, digits, _ or -", c.Name)
		}
		if seen[c.Name] {
			return fmt.Errorf("connection %q: duplicate (or reserved) name", c.Name)
		}
		seen[c.Name] = true
		switch c.Type {
		case "http", "sse":
			if c.URL == "" {
				return fmt.Errorf("connection %q: url required", c.Name)
			}
		case "stdio":
			if c.Command == "" {
				return fmt.Errorf("connection %q: command required", c.Name)
			}
		default:
			return fmt.Errorf("connection %q: type must be http, sse or stdio", c.Name)
		}
	}
	return nil
}

// Build returns the mcpServers map for account. Connections whose secrets are
// missing are skipped and reported in warnings, so one bad token never blocks Mark.
func Build(base map[string]any, conns []Connection, account string, secrets Secrets) (servers map[string]any, warnings []string) {
	servers = map[string]any{}
	for k, v := range base {
		servers[k] = v
	}
	for _, c := range conns {
		if len(c.Accounts) > 0 && !slices.Contains(c.Accounts, account) {
			continue
		}
		entry, err := entryFor(c, secrets)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: %v", c.Name, err))
			continue
		}
		servers[c.Name] = entry
	}
	return servers, warnings
}

func entryFor(c Connection, secrets Secrets) (map[string]any, error) {
	var firstErr error
	expand := func(s string) string {
		return secretRe.ReplaceAllStringFunc(s, func(m string) string {
			name := secretRe.FindStringSubmatch(m)[1]
			v, err := secrets.Get(name)
			if err != nil && firstErr == nil {
				firstErr = err
			}
			return v
		})
	}
	expandMap := func(m map[string]string) map[string]string {
		if len(m) == 0 {
			return nil
		}
		out := make(map[string]string, len(m))
		for k, v := range m {
			out[k] = expand(v)
		}
		return out
	}
	entry := map[string]any{"type": c.Type}
	if c.Type == "stdio" {
		args := make([]string, len(c.Args))
		for i, a := range c.Args {
			args[i] = expand(a)
		}
		entry["command"] = expand(c.Command)
		entry["args"] = args
		if env := expandMap(c.Env); env != nil {
			entry["env"] = env
		}
	} else {
		entry["url"] = expand(c.URL)
		if h := expandMap(c.Headers); h != nil {
			entry["headers"] = h
		}
	}
	return entry, firstErr
}

// WriteFile writes {"mcpServers": servers} to dir/mcp-<account>.json (0600) and
// returns its path, so tokens never appear on a command line.
func WriteFile(dir, account string, servers map[string]any) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	raw, err := json.MarshalIndent(map[string]any{"mcpServers": servers}, "", "  ")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "mcp-"+account+".json")
	return path, os.WriteFile(path, raw, 0o600)
}
