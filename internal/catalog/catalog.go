// Package catalog learns what each connection's tools do by asking the MCP servers
// themselves (tools/list): their annotations (readOnlyHint, destructiveHint,
// idempotentHint, openWorldHint) feed access.Classify. Tools Mark never listed
// are classified by name alone.
package catalog

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mark/internal/access"
)

// Tool is one catalogued tool.
type Tool struct {
	Name   string // full name: mcp__<conn>__<tool>
	Attrs  access.Attrs
	Effect access.Effect
}

// Status is what Mark knows about one connection.
type Status struct {
	Conn    string
	Tools   []Tool
	Fetched time.Time
	Err     string
}

// Catalog is safe for concurrent use.
type Catalog struct {
	log   *slog.Logger
	mu    sync.RWMutex
	tools map[string]access.Attrs
	conns map[string]*Status
}

// New returns an empty catalog.
func New(log *slog.Logger) *Catalog {
	return &Catalog{log: log, tools: map[string]access.Attrs{}, conns: map[string]*Status{}}
}

// Attrs returns what the server said about a tool (Annotated false when unknown).
func (c *Catalog) Attrs(tool string) access.Attrs {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.tools[tool]
}

// Status returns a copy of a connection's state (nil if never fetched).
func (c *Catalog) Status(conn string) *Status {
	c.mu.RLock()
	defer c.mu.RUnlock()
	s, ok := c.conns[conn]
	if !ok {
		return nil
	}
	cp := *s
	cp.Tools = append([]Tool(nil), s.Tools...)
	return &cp
}

// Refresh lists a connection's tools. entry is its mcpServers entry (as built by
// connections.Build, with secrets filled in).
func (c *Catalog) Refresh(ctx context.Context, conn string, entry map[string]any) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	tools, err := c.list(ctx, entry)
	st := &Status{Conn: conn, Fetched: time.Now()}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		st.Err = err.Error()
		if old, ok := c.conns[conn]; ok && len(old.Tools) > 0 {
			st.Tools = old.Tools // keep what we knew
		}
		c.conns[conn] = st
		return fmt.Errorf("catalog %s: %w", conn, err)
	}
	prefix := "mcp__" + conn + "__"
	for k := range c.tools {
		if strings.HasPrefix(k, prefix) {
			delete(c.tools, k)
		}
	}
	for _, t := range tools {
		name := prefix + t.Name
		a := attrsOf(t)
		c.tools[name] = a
		st.Tools = append(st.Tools, Tool{Name: name, Attrs: a, Effect: access.Classify(name, a)})
	}
	sort.Slice(st.Tools, func(i, j int) bool { return st.Tools[i].Name < st.Tools[j].Name })
	c.conns[conn] = st
	c.log.Info("catalog refreshed", "connection", conn, "tools", len(tools))
	return nil
}

func attrsOf(t *mcp.Tool) access.Attrs {
	a := t.Annotations
	if a == nil {
		return access.Attrs{}
	}
	return access.Attrs{
		Annotated: true, ReadOnly: a.ReadOnlyHint, Destructive: a.DestructiveHint,
		Idempotent: a.IdempotentHint, OpenWorld: a.OpenWorldHint, Title: a.Title,
	}
}

func (c *Catalog) list(ctx context.Context, entry map[string]any) ([]*mcp.Tool, error) {
	t, err := c.transport(entry)
	if err != nil {
		return nil, err
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "mark-catalog", Version: "0.1.0"}, nil)
	cs, err := client.Connect(ctx, t, nil)
	if err != nil {
		return nil, err
	}
	defer cs.Close()
	var out []*mcp.Tool
	for tool, err := range cs.Tools(ctx, nil) {
		if err != nil {
			return nil, err
		}
		out = append(out, tool)
	}
	return out, nil
}

func (c *Catalog) transport(entry map[string]any) (mcp.Transport, error) {
	str := func(k string) string { s, _ := entry[k].(string); return s }
	strMap := func(k string) map[string]string {
		switch m := entry[k].(type) {
		case map[string]string:
			return m
		case map[string]any:
			out := map[string]string{}
			for k, v := range m {
				out[k] = fmt.Sprint(v)
			}
			return out
		}
		return nil
	}
	switch str("type") {
	case "http":
		return &mcp.StreamableClientTransport{Endpoint: str("url"), HTTPClient: headerClient(strMap("headers")), MaxRetries: -1}, nil
	case "sse":
		return &mcp.SSEClientTransport{Endpoint: str("url"), HTTPClient: headerClient(strMap("headers"))}, nil
	case "stdio":
		var args []string
		switch a := entry["args"].(type) {
		case []string:
			args = a
		case []any:
			for _, v := range a {
				args = append(args, fmt.Sprint(v))
			}
		}
		cmd := exec.Command(str("command"), args...)
		cmd.Env = os.Environ()
		for k, v := range strMap("env") {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		hide(cmd)
		return &mcp.CommandTransport{Command: cmd}, nil
	}
	return nil, fmt.Errorf("unsupported connection type %q", str("type"))
}

type headerRT struct {
	base    http.RoundTripper
	headers map[string]string
}

func (h headerRT) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	for k, v := range h.headers {
		r.Header.Set(k, v)
	}
	return h.base.RoundTrip(r)
}

func headerClient(headers map[string]string) *http.Client {
	return &http.Client{Transport: headerRT{base: http.DefaultTransport, headers: headers}}
}

// Summary describes a connection's tools for the owner, grouped by effect.
func Summary(conn string, st *Status, cut bool) string {
	var sb strings.Builder
	state := ""
	if cut {
		state = " · ✂️ cortada"
	}
	if st == nil {
		return "*" + conn + "*" + state + " · sin catálogo todavía (clasifico por nombre)"
	}
	fmt.Fprintf(&sb, "*%s*%s", conn, state)
	if st.Err != "" {
		fmt.Fprintf(&sb, " · ⚠️ %s", truncate(st.Err, 120))
	}
	if len(st.Tools) == 0 {
		sb.WriteString("\nsin herramientas conocidas")
		return sb.String()
	}
	groups := map[access.Effect][]string{}
	annotated := 0
	for _, t := range st.Tools {
		if t.Attrs.Annotated {
			annotated++
		}
		groups[t.Effect] = append(groups[t.Effect], access.ToolName(t.Name)+flags(t.Attrs))
	}
	fmt.Fprintf(&sb, " · %d herramientas, %d con anotaciones", len(st.Tools), annotated)
	for _, e := range []struct {
		eff   access.Effect
		label string
	}{{access.Read, "lectura"}, {access.Write, "escritura"}, {access.Critical, "críticas"}} {
		if names := groups[e.eff]; len(names) > 0 {
			fmt.Fprintf(&sb, "\n%s (%d): %s", e.label, len(names), truncate(strings.Join(names, ", "), 600))
		}
	}
	return sb.String()
}

// flags marks the hints a tool declared: R read-only, D destructive, I idempotent, W open world.
func flags(a access.Attrs) string {
	if !a.Annotated {
		return ""
	}
	var f []string
	if a.ReadOnly {
		f = append(f, "R")
	}
	if a.Destructive != nil && *a.Destructive && !a.ReadOnly {
		f = append(f, "D")
	}
	if a.Idempotent {
		f = append(f, "I")
	}
	if a.OpenWorld == nil || *a.OpenWorld {
		f = append(f, "W")
	}
	if len(f) == 0 {
		return ""
	}
	return "[" + strings.Join(f, "") + "]"
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
