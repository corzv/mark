package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"mark/internal/bridge"
	"mark/internal/catalog"
	"mark/internal/config"
	"mark/internal/connections"
	"mark/internal/grants"
	"mark/internal/guard"
	"mark/internal/mcpserver"
	"mark/internal/secret"
	"mark/internal/store"
)

// liveConnections are the configured connections the owner hasn't cut (/cut).
func liveConnections(cfg *config.Config, st *store.Store) []connections.Connection {
	cut, _ := st.KeysWithPrefix(bridge.CutPrefix)
	out := make([]connections.Connection, 0, len(cfg.ConnectionList()))
	for _, c := range cfg.ConnectionList() {
		if !slices.Contains(cut, c.Name) {
			out = append(out, c)
		}
	}
	return out
}

// newGuard builds the path guard: credentials, Mark's own data (except the inbox)
// and every Claude account's login are off limits; projects, and the extra roots
// (a person's own working folder), are always fine.
func newGuard(cfg *config.Config, inbox string, extra ...string) (*guard.Guard, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	gc := cfg.Guard
	gc.Deny = append([]string{}, gc.Deny...)
	for _, dir := range cfg.AccountDirs() {
		if dir != "" {
			gc.Deny = append(gc.Deny, filepath.Join(dir, ".credentials.json"))
		}
	}
	projects := make([]string, 0, len(cfg.Projects))
	for _, dir := range cfg.Projects {
		projects = append(projects, dir)
	}
	return guard.New(gc, home, cfg.DataDir, inbox, append(projects, extra...)), nil
}

// runHook is `mark hook pre-tool-use [person ID]`, run by Claude Code before every
// tool call. It prints only the hook's JSON and never fails open on a path it
// can't judge. In a session run for someone in the agenda it also checks the call
// against their permissions as they are now in Mark's database.
func runHook(configPath string, args []string) {
	if len(args) == 1 && args[0] == "terminal" {
		runTerminalHook(configPath)
		return
	}
	if len(args) == 1 && args[0] == "status" {
		runStatusHook(configPath)
		return
	}
	var personID int64
	switch {
	case len(args) == 1 && args[0] == "pre-tool-use":
	case len(args) == 3 && args[0] == "pre-tool-use" && args[1] == "person":
		id, err := strconv.ParseInt(args[2], 10, 64)
		if err != nil {
			denyHook(os.Stdout, "Mark's hook got a bad person id")
			return
		}
		personID = id
	default:
		fmt.Fprintln(os.Stderr, "usage: mark hook [-config path] pre-tool-use [person ID]")
		os.Exit(2)
	}
	cfg, err := loadConfig(configPath)
	if err != nil {
		denyHook(os.Stdout, "Mark's guard could not load its config: "+err.Error())
		return
	}
	var extra []string
	if personID != 0 {
		// Their own working folder lives in Mark's data, which is off limits otherwise.
		extra = append(extra, personHome(cfg, personID))
	}
	g, err := newGuard(cfg, filepath.Join(cfg.DataDir, "inbox"), extra...)
	if err != nil {
		denyHook(os.Stdout, "Mark's guard failed: "+err.Error())
		return
	}
	if personID == 0 {
		if err := g.RunHook(os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		return
	}
	var ev guard.HookInput
	if err := json.NewDecoder(io.LimitReader(os.Stdin, 8<<20)).Decode(&ev); err != nil {
		denyHook(os.Stdout, "Mark's hook could not read the tool call: "+err.Error())
		return
	}
	if r := g.Check(ev.ToolName, ev.ToolInput, ev.Cwd); r.Verdict == guard.Block {
		denyHook(os.Stdout, "Blocked by Mark's guard: "+r.Reason+". This path is off limits; do not try another way.")
		return
	}
	verdict, reason := personScope(cfg, personID, ev)
	switch verdict {
	case grants.Deny:
		denyHook(os.Stdout, "Outside this person's permissions: "+reason+". Don't try another way; tell them in one line.")
	case grants.Ask:
		// Mark's approval tool sets the level (free, their code, or refused).
		fmt.Fprintf(os.Stdout, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask","permissionDecisionReason":%q}}`+"\n", "Mark checks this person's permissions")
	}
}

// personScope reads someone's permissions from Mark's database (read-only: Mark
// has it open) and judges the call.
func personScope(cfg *config.Config, id int64, ev guard.HookInput) (grants.Verdict, string) {
	st, err := store.OpenReadOnly(filepath.Join(cfg.DataDir, "mark.db"))
	if err != nil {
		return grants.Deny, "Mark's hook could not read the permissions: " + err.Error()
	}
	defer st.Close()
	people, err := st.People()
	if err != nil {
		return grants.Deny, "Mark's hook could not read the agenda"
	}
	var p *store.Person
	for i := range people {
		if people[i].ID == id {
			p = &people[i]
		}
	}
	if p == nil || p.Suspended || p.Onboarded.IsZero() {
		return grants.Deny, "this person has no access now"
	}
	raw, err := st.Grants(id)
	if err != nil {
		return grants.Deny, "Mark's hook could not read the permissions"
	}
	var gs []grants.Grant
	for _, r := range raw {
		if g, err := grants.Parse(r); err == nil {
			gs = append(gs, g)
		}
	}
	set := grants.Resolve(gs, cfg.FolderOptions(), personHome(cfg, id))
	if set.Empty() {
		return grants.Deny, "this person has no permissions now"
	}
	return set.Scope(ev.ToolName, ev.ToolInput, ev.Cwd)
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
// a person's permissions list them on purpose.
func (d *delegateHost) only(names []string) []connections.Connection {
	var out []connections.Connection
	for _, c := range d.cfg.ConnectionList() {
		if slices.Contains(names, c.Name) {
			c.Accounts = nil
			out = append(out, c)
		}
	}
	return out
}

func (d *delegateHost) Open(id int64, conns []string, approve mcpserver.ApproveFunc, tools mcpserver.DelegateTools) (string, []string, func(), error) {
	entry, remove, err := d.srv.Delegate(approve, tools)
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

// refreshGrantedConnections learns, in the background, what the tools of every
// connection someone in the agenda may use do.
func (d *delegateHost) refreshGrantedConnections(ctx context.Context, st *store.Store, log *slog.Logger) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(5 * time.Second): // let Mark finish starting first
	}
	cut, _ := st.KeysWithPrefix(bridge.CutPrefix)
	seen := map[string]bool{}
	people, _ := st.People()
	for _, p := range people {
		raw, _ := st.Grants(p.ID)
		for _, r := range raw {
			g, err := grants.Parse(r)
			if err != nil || g.Kind != grants.MCP || seen[g.Target] || slices.Contains(cut, g.Target) {
				continue
			}
			seen[g.Target] = true
			if err := d.RefreshCatalog(ctx, g.Target); err != nil {
				log.Warn("catalog", "err", err)
			}
		}
	}
}

// personHome is someone's own working folder (bridge.personHome, from the hook's side).
func personHome(cfg *config.Config, id int64) string {
	return filepath.Join(cfg.DataDir, "people", strconv.FormatInt(id, 10))
}
