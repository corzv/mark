package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"mark/internal/bridge"
	"mark/internal/config"
	"mark/internal/connections"
	"mark/internal/secret"
	"mark/internal/store"
	"mark/internal/ui"
)

// teamHost lets the window make MCP connections (kept in team.yaml). They give
// access, so saving one asks for the authenticator code.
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
			return errors.New("the URL must be https:// (or http://localhost)")
		}
	case "stdio":
		f := strings.Fields(in.Command)
		if len(f) == 0 {
			return errors.New("the command is missing")
		}
		c.Command, c.Args = f[0], f[1:]
	default:
		return errors.New("type: http, sse or stdio")
	}
	token := strings.TrimSpace(in.Token)
	ref := "${secret:" + connSecret(name) + "}"
	switch {
	case token != "":
		if c.Type == "stdio" {
			v := strings.TrimSpace(in.EnvVar)
			if v == "" {
				return errors.New("say which environment variable takes the token (e.g. GITHUB_TOKEN)")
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
			return fmt.Errorf("saved the connection but not its token: %w", err)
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
	t.br.ConnectionRemoved(name)
	return nil
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
