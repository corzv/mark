package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"gopkg.in/yaml.v3"

	"mark/internal/connections"
)

// MCP connections come from config.yaml and from the window. The ones made in the
// window live in DataDir/team.yaml, written whole by Mark, so the owner's
// config.yaml is never rewritten. Names are unique across both; the config.yaml
// ones can only be changed there. (Roles were replaced by per-person permissions,
// package grants; a roles: section left in either file is ignored.)

// teamFile is DataDir/team.yaml.
type teamFile struct {
	Connections []connections.Connection `yaml:"connections,omitempty"`
}

// TeamPath is where the connections made in the window are kept.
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
	c.appConns = map[string]bool{}
	for _, conn := range t.Connections {
		if slices.ContainsFunc(c.Connections, func(x connections.Connection) bool { return x.Name == conn.Name }) {
			continue // config.yaml wins
		}
		c.Connections = append(c.Connections, conn)
		c.appConns[conn.Name] = true
	}
	return nil
}

// ConnectionList returns a copy of the MCP connections.
func (c *Config) ConnectionList() []connections.Connection {
	c.teamMu.RLock()
	defer c.teamMu.RUnlock()
	return slices.Clone(c.Connections)
}

// FromApp reports whether a connection was made in the window.
func (c *Config) FromApp(name string) bool {
	c.teamMu.RLock()
	defer c.teamMu.RUnlock()
	return c.appConns[name]
}

// saveTeamLocked writes the window's connections; teamMu must be held.
func (c *Config) saveTeamLocked() error {
	var t teamFile
	for _, conn := range c.Connections {
		if c.appConns[conn.Name] {
			t.Connections = append(t.Connections, conn)
		}
	}
	raw, err := yaml.Marshal(t)
	if err != nil {
		return err
	}
	head := []byte("# MCP connections made in Mark's window. Mark rewrites this file;\n# edit them in the window (or move them to config.yaml to manage them there).\n")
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
	if c.appConns == nil {
		c.appConns = map[string]bool{}
	}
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
		return fmt.Errorf("the connection %q is in config.yaml: change it there", conn.Name)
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

// DeleteConnection removes an MCP connection made in the window.
func (c *Config) DeleteConnection(name string) error {
	c.teamMu.Lock()
	defer c.teamMu.Unlock()
	if !c.appConns[name] {
		return fmt.Errorf("the connection %q was not made in the app (or doesn't exist)", name)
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
