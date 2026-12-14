package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"

	"mark/internal/bridge"
	"mark/internal/catalog"
	"mark/internal/config"
	"mark/internal/connections"
	"mark/internal/guard"
	"mark/internal/mcpserver"
	"mark/internal/secret"
	"mark/internal/store"
)

// liveConnections are the configured connections the owner hasn't cut (/cut).
func liveConnections(cfg *config.Config, st *store.Store) []connections.Connection {
	cut, _ := st.KeysWithPrefix(bridge.CutPrefix)
	out := make([]connections.Connection, 0, len(cfg.Connections))
	for _, c := range cfg.Connections {
		if !slices.Contains(cut, c.Name) {
			out = append(out, c)
		}
	}
	return out
}

// newGuard builds the path guard: credentials, Mark's own data (except the inbox)
// and every Claude account's login are off limits; projects are always fine.
func newGuard(cfg *config.Config, inbox string) (*guard.Guard, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	gc := cfg.Guard
	gc.Deny = append([]string{}, gc.Deny...)
	for _, acc := range cfg.Claude.Accounts {
		if acc.ConfigDir != "" {
			gc.Deny = append(gc.Deny, filepath.Join(acc.ConfigDir, ".credentials.json"))
		}
	}
	projects := make([]string, 0, len(cfg.Projects))
	for _, dir := range cfg.Projects {
		projects = append(projects, dir)
	}
	return guard.New(gc, home, cfg.DataDir, inbox, projects), nil
}

// runHook is `mark hook pre-tool-use`, run by Claude Code before every tool call.
// It prints only the hook's JSON and never fails open on a path it can't judge.
func runHook(configPath string, args []string) {
	if len(args) != 1 || args[0] != "pre-tool-use" {
		fmt.Fprintln(os.Stderr, "usage: mark hook [-config path] pre-tool-use")
		os.Exit(2)
	}
	cfg, err := loadConfig(configPath)
	if err != nil {
		denyHook(os.Stdout, "Mark's guard could not load its config: "+err.Error())
		return
	}
	g, err := newGuard(cfg, filepath.Join(cfg.DataDir, "inbox"))
	if err != nil {
		denyHook(os.Stdout, "Mark's guard failed: "+err.Error())
		return
	}
	if err := g.RunHook(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
}

func denyHook(w io.Writer, reason string) {
	fmt.Fprintf(w, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":%q}}`+"\n", reason)
}

// delegateHost builds the per-person plumbing for bridge.Delegates.
type delegateHost struct {
	srv    *mcpserver.Server
	cfg    *config.Config
	vault  *secret.Vault
	cat    *catalog.Catalog
	runDir string
}

// only returns the named connections, available whatever Claude account runs them:
// a role lists them on purpose.
func (d *delegateHost) only(names []string) []connections.Connection {
	var out []connections.Connection
	for _, c := range d.cfg.Connections {
		if slices.Contains(names, c.Name) {
			c.Accounts = nil
			out = append(out, c)
		}
	}
	return out
}

func (d *delegateHost) Open(id int64, conns []string, approve mcpserver.ApproveFunc) (string, []string, func(), error) {
	entry, remove, err := d.srv.Delegate(approve)
	if err != nil {
		return "", nil, nil, err
	}
	servers, warnings := connections.Build(map[string]any{mcpserver.ServerName: entry}, d.only(conns), "", d.vault)
	path, err := connections.WriteFile(d.runDir, fmt.Sprintf("person-%d", id), servers)
	if err != nil {
		remove()
		return "", nil, nil, err
	}
	return path, warnings, func() {
		remove()
		_ = os.Remove(path)
	}, nil
}

func (d *delegateHost) RefreshCatalog(ctx context.Context, conn string) error {
	servers, warnings := connections.Build(nil, d.only([]string{conn}), "", d.vault)
	entry, ok := servers[conn].(map[string]any)
	if !ok {
		return fmt.Errorf("connection %s unavailable: %v", conn, warnings)
	}
	return d.cat.Refresh(ctx, conn, entry)
}

// refreshRoleConnections learns, in the background, what the tools of every
// connection some role uses do.
func (d *delegateHost) refreshRoleConnections(ctx context.Context, st *store.Store, log *slog.Logger) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(5 * time.Second): // let Mark finish starting first
	}
	cut, _ := st.KeysWithPrefix(bridge.CutPrefix)
	seen := map[string]bool{}
	for _, name := range d.cfg.RoleNames() {
		for _, conn := range d.cfg.Roles[name].Connections {
			if seen[conn] || slices.Contains(cut, conn) {
				continue
			}
			seen[conn] = true
			if err := d.RefreshCatalog(ctx, conn); err != nil {
				log.Warn("catalog", "err", err)
			}
		}
	}
}
