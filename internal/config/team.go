package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"gopkg.in/yaml.v3"

	"mark/internal/access"
	"mark/internal/connections"
)

// Roles and MCP connections come from config.yaml and from the window. The ones
// made in the window live in DataDir/team.yaml, written whole by Mark, so the
// owner's config.yaml is never rewritten. Names are unique across both; the
// config.yaml ones can only be changed there.

// teamFile is DataDir/team.yaml.
type teamFile struct {
	Roles       map[string]*access.Role  `yaml:"roles,omitempty"`
	Connections []connections.Connection `yaml:"connections,omitempty"`
}

// TeamPath is where the roles and connections made in the window are kept.
func (c *Config) TeamPath() string { return filepath.Join(c.DataDir, "team.yaml") }

// loadTeam merges team.yaml into the config (before validation).
func (c *Config) loadTeam() error {
	raw, err := os.ReadFile(c.TeamPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var t teamFile
	if err := yaml.Unmarshal(raw, &t); err != nil {
		return fmt.Errorf("parse %s: %w", c.TeamPath(), err)
	}
	c.appRoles, c.appConns = map[string]bool{}, map[string]bool{}
	for _, conn := range t.Connections {
		if slices.ContainsFunc(c.Connections, func(x connections.Connection) bool { return x.Name == conn.Name }) {
			continue // config.yaml wins
		}
		c.Connections = append(c.Connections, conn)
		c.appConns[conn.Name] = true
	}
	for name, r := range t.Roles {
		if _, ok := c.Roles[name]; ok {
			continue
		}
		if c.Roles == nil {
			c.Roles = map[string]*access.Role{}
		}
		c.Roles[name] = r
		c.appRoles[name] = true
	}
	return nil
}

// Role returns a role (nil if there is none).
func (c *Config) Role(name string) *access.Role {
	c.teamMu.RLock()
	defer c.teamMu.RUnlock()
	return c.Roles[name]
}

// RoleNames returns role names sorted alphabetically.
func (c *Config) RoleNames() []string {
	c.teamMu.RLock()
	defer c.teamMu.RUnlock()
	return sortedKeys(c.Roles)
}

// ConnectionList returns a copy of the MCP connections.
func (c *Config) ConnectionList() []connections.Connection {
	c.teamMu.RLock()
	defer c.teamMu.RUnlock()
	return slices.Clone(c.Connections)
}

// FromApp reports whether a role ("role") or connection ("connection") was made in the window.
func (c *Config) FromApp(kind, name string) bool {
	c.teamMu.RLock()
	defer c.teamMu.RUnlock()
	if kind == "role" {
		return c.appRoles[name]
	}
	return c.appConns[name]
}

// saveTeamLocked writes the window's roles and connections; teamMu must be held.
func (c *Config) saveTeamLocked() error {
	t := teamFile{Roles: map[string]*access.Role{}}
	for name := range c.appRoles {
		t.Roles[name] = c.Roles[name]
	}
	for _, conn := range c.Connections {
		if c.appConns[conn.Name] {
			t.Connections = append(t.Connections, conn)
		}
	}
	raw, err := yaml.Marshal(t)
	if err != nil {
		return err
	}
	head := []byte("# Roles and MCP connections made in Mark's window. Mark rewrites this file;\n# edit them in the window (or move them to config.yaml to manage them there).\n")
	if err := os.MkdirAll(c.DataDir, 0o700); err != nil {
		return err
	}
	tmp := c.TeamPath() + ".tmp"
	if err := os.WriteFile(tmp, append(head, raw...), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, c.TeamPath())
}

func (c *Config) initTeamLocked() {
	if c.appRoles == nil {
		c.appRoles = map[string]bool{}
	}
	if c.appConns == nil {
		c.appConns = map[string]bool{}
	}
	if c.Roles == nil {
		c.Roles = map[string]*access.Role{}
	}
}

// SaveRole creates or replaces a role made in the window.
func (c *Config) SaveRole(name string, r access.Role) error {
	if !accountName.MatchString(name) {
		return errors.New("el nombre del rol va en minúsculas, sin espacios (letras, números, - y _)")
	}
	r.Tools = nil // per-tool rules are written in config.yaml
	if err := r.Prepare(name); err != nil {
		return err
	}
	c.teamMu.Lock()
	defer c.teamMu.Unlock()
	c.initTeamLocked()
	if _, ok := c.Roles[name]; ok && !c.appRoles[name] {
		return fmt.Errorf("el rol %q está en config.yaml: cámbialo ahí", name)
	}
	for _, conn := range r.Connections {
		if !slices.ContainsFunc(c.Connections, func(x connections.Connection) bool { return x.Name == conn }) {
			return fmt.Errorf("no existe la conexión %q", conn)
		}
	}
	old, had := c.Roles[name], c.appRoles[name]
	c.Roles[name], c.appRoles[name] = &r, true
	if err := c.saveTeamLocked(); err != nil {
		if had {
			c.Roles[name] = old
		} else {
			delete(c.Roles, name)
			delete(c.appRoles, name)
		}
		return err
	}
	return nil
}

// DeleteRole removes a role made in the window.
func (c *Config) DeleteRole(name string) error {
	c.teamMu.Lock()
	defer c.teamMu.Unlock()
	if !c.appRoles[name] {
		return fmt.Errorf("el rol %q no se hizo en la app (o no existe)", name)
	}
	old := c.Roles[name]
	delete(c.Roles, name)
	delete(c.appRoles, name)
	if err := c.saveTeamLocked(); err != nil {
		c.Roles[name], c.appRoles[name] = old, true
		return err
	}
	return nil
}

// SaveConnection adds or replaces an MCP connection made in the window.
func (c *Config) SaveConnection(conn connections.Connection) error {
	conn.Accounts = nil
	if err := connections.Validate([]connections.Connection{conn}); err != nil {
		return err
	}
	c.teamMu.Lock()
	defer c.teamMu.Unlock()
	c.initTeamLocked()
	i := slices.IndexFunc(c.Connections, func(x connections.Connection) bool { return x.Name == conn.Name })
	if i >= 0 && !c.appConns[conn.Name] {
		return fmt.Errorf("la conexión %q está en config.yaml: cámbiala ahí", conn.Name)
	}
	prev := slices.Clone(c.Connections)
	if i >= 0 {
		c.Connections[i] = conn
	} else {
		c.Connections = append(c.Connections, conn)
	}
	c.appConns[conn.Name] = true
	if err := c.saveTeamLocked(); err != nil {
		c.Connections = prev
		if i < 0 {
			delete(c.appConns, conn.Name)
		}
		return err
	}
	return nil
}

// DeleteConnection removes an MCP connection made in the window; no role may use it.
func (c *Config) DeleteConnection(name string) error {
	c.teamMu.Lock()
	defer c.teamMu.Unlock()
	if !c.appConns[name] {
		return fmt.Errorf("la conexión %q no se hizo en la app (o no existe)", name)
	}
	for rn, r := range c.Roles {
		if r.Uses(name) {
			return fmt.Errorf("el rol %q la usa: quítala del rol primero", rn)
		}
	}
	prev := slices.Clone(c.Connections)
	c.Connections = slices.DeleteFunc(c.Connections, func(x connections.Connection) bool { return x.Name == name })
	delete(c.appConns, name)
	if err := c.saveTeamLocked(); err != nil {
		c.Connections, c.appConns[name] = prev, true
		return err
	}
	return nil
}
