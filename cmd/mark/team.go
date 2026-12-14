package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"mark/internal/access"
	"mark/internal/bridge"
	"mark/internal/config"
	"mark/internal/connections"
	"mark/internal/secret"
	"mark/internal/store"
	"mark/internal/ui"
)

// teamHost lets the window make roles and MCP connections (kept in team.yaml).
// Both give access, so saving them asks for the authenticator code.
type teamHost struct {
	cfg       *config.Config
	br        *bridge.Bridge
	st        *store.Store
	vault     *secret.Vault
	delegates *delegateHost
	log       *slog.Logger
}

func connSecret(name string) string { return "conn-" + name }

// learn reads what the connection's tools do, in the background.
func (t *teamHost) learn(conns ...string) {
	go func() {
		for _, c := range conns {
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			if err := t.delegates.RefreshCatalog(ctx, c); err != nil {
				t.log.Warn("catalog", "connection", c, "err", err)
			}
			cancel()
		}
	}()
}

func (t *teamHost) SaveRole(in ui.RoleIn) error {
	if err := t.br.VerifyCode(in.Code); err != nil {
		return err
	}
	r := access.Role{Description: strings.TrimSpace(in.Description), Connections: in.Connections,
		Read: access.Level(in.Read), Write: access.Level(in.Write), Critical: access.Level(in.Critical), MaxActionsPerHour: in.PerHour}
	name := strings.ToLower(strings.TrimSpace(in.Name))
	if err := t.cfg.SaveRole(name, r); err != nil {
		return err
	}
	n := t.br.RoleChanged(name)
	t.log.Info("role saved from the window", "role", name, "sessions_ended", n)
	t.learn(r.Connections...)
	return nil
}

func (t *teamHost) DeleteRole(name string) error {
	people, err := t.st.People()
	if err != nil {
		return err
	}
	var users []string
	for _, p := range people {
		if p.Role == name {
			users = append(users, p.Name)
		}
	}
	if len(users) > 0 {
		return fmt.Errorf("lo tienen %s: cámbiales el rol primero", strings.Join(users, ", "))
	}
	return t.cfg.DeleteRole(name)
}

func (t *teamHost) SaveConnection(in ui.ConnIn) error {
	if err := t.br.VerifyCode(in.Code); err != nil {
		return err
	}
	name := strings.TrimSpace(in.Name)
	var prev *connections.Connection
	for _, c := range t.cfg.ConnectionList() {
		if c.Name == name {
			prev = &c
		}
	}
	c := connections.Connection{Name: name, Type: in.Type}
	switch in.Type {
	case "http", "sse":
		c.URL = strings.TrimSpace(in.URL)
		if !strings.HasPrefix(c.URL, "https://") && !strings.HasPrefix(c.URL, "http://127.0.0.1") && !strings.HasPrefix(c.URL, "http://localhost") {
			return errors.New("la URL debe ser https:// (o http://localhost)")
		}
	case "stdio":
		f := strings.Fields(in.Command)
		if len(f) == 0 {
			return errors.New("falta el comando")
		}
		c.Command, c.Args = f[0], f[1:]
	default:
		return errors.New("tipo: http, sse o stdio")
	}
	token := strings.TrimSpace(in.Token)
	ref := "${secret:" + connSecret(name) + "}"
	switch {
	case token != "":
		if c.Type == "stdio" {
			v := strings.TrimSpace(in.EnvVar)
			if v == "" {
				return errors.New("di en qué variable de entorno va el token (ej. GITHUB_TOKEN)")
			}
			c.Env = map[string]string{v: ref}
		} else {
			h := orDefault(strings.TrimSpace(in.Header), "Authorization")
			value := ref
			if strings.EqualFold(h, "Authorization") {
				value = "Bearer " + ref
			}
			c.Headers = map[string]string{h: value}
		}
	case prev != nil && prev.Type == c.Type: // editing without a new token keeps the old one
		c.Headers, c.Env = prev.Headers, prev.Env
	}
	if err := t.cfg.SaveConnection(c); err != nil {
		return err
	}
	if token != "" {
		if err := t.vault.Set(connSecret(name), token); err != nil {
			return fmt.Errorf("guardé la conexión pero no su token: %w", err)
		}
	}
	t.br.ConnectionChanged(name)
	t.log.Info("connection saved from the window", "connection", name, "type", c.Type)
	t.learn(name)
	return nil
}

func (t *teamHost) DeleteConnection(name string) error {
	if err := t.cfg.DeleteConnection(name); err != nil {
		return err
	}
	_ = t.vault.Delete(connSecret(name))
	t.br.ConnectionChanged(name)
	return nil
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
