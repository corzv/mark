package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"mark/internal/bridge"
	"mark/internal/config"
)

// accountsHost lets the window list, add, remove and sign in to Claude accounts.
// Switching between them is the /account command, so it behaves as on WhatsApp.
type accountsHost struct {
	cfg      *config.Config
	br       *bridge.Bridge
	terminal func(title, command string) func() error
}

type accountView struct {
	Name    string `json:"name"`
	Dir     string `json:"dir"`
	Current bool   `json:"current"`
	Default bool   `json:"default"`
	config.Login
}

func tilde(p string) string {
	home, err := os.UserHomeDir()
	if p == "" {
		return "~/.claude (predeterminada de Claude)"
	}
	if err == nil && strings.HasPrefix(strings.ToLower(p), strings.ToLower(home)) {
		return "~" + filepath.ToSlash(p[len(home):])
	}
	return filepath.ToSlash(p)
}

func (a *accountsHost) List() any {
	cur := a.br.Snapshot().Account
	dirs := a.cfg.AccountDirs()
	list := []accountView{}
	for _, n := range a.cfg.AccountNames() {
		list = append(list, accountView{Name: n, Dir: tilde(dirs[n]), Current: n == cur, Default: n == a.cfg.Claude.DefaultAccount, Login: config.AccountLogin(dirs[n])})
	}
	found := a.cfg.DiscoverAccounts()
	if found == nil {
		found = []config.FoundAccount{}
	}
	return map[string]any{"accounts": list, "found": found}
}

func (a *accountsHost) Add(name, dir string) error {
	return a.cfg.AddAccount(strings.ToLower(name), dir)
}

func (a *accountsHost) Remove(name string) error {
	if a.br.Snapshot().Account == name {
		return errors.New("es la cuenta en uso: cámbiate a otra primero")
	}
	return a.cfg.RemoveAccount(name)
}

// Login opens a terminal that signs the account in with Claude Code.
func (a *accountsHost) Login(name string) error {
	acc, ok := a.cfg.Account(name)
	if !ok {
		return errors.New("no existe esa cuenta")
	}
	cmd := "Remove-Item Env:CLAUDE_CONFIG_DIR -ErrorAction SilentlyContinue; claude auth login"
	if acc.ConfigDir != "" {
		cmd = "$env:CLAUDE_CONFIG_DIR='" + strings.ReplaceAll(acc.ConfigDir, "'", "''") + "'; claude auth login"
	}
	return a.terminal("Claude · "+name, cmd)()
}
