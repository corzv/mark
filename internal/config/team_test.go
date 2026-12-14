package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mark/internal/access"
	"mark/internal/connections"
)

func TestRolesAndConnectionsFromTheWindow(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	_ = os.MkdirAll(filepath.Join(home, "dev"), 0o700)
	data := filepath.Join(home, "data")
	path := filepath.Join(home, "config.yaml")
	yaml := accountsYAML + "data_dir: " + filepath.ToSlash(data) + "\r\n" +
		"connections:\r\n  - name: repos\r\n    type: http\r\n    url: https://example.com/mcp\r\n" +
		"roles:\r\n  dev:\r\n    connections: [repos]\r\n"
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.SaveRole("dev", access.Role{Connections: []string{"repos"}}); err == nil {
		t.Fatal("overwrote a config.yaml role")
	}
	if err := cfg.SaveRole("ops", access.Role{Connections: []string{"admin"}}); err == nil {
		t.Fatal("a role with an unknown connection was saved")
	}
	admin := connections.Connection{Name: "admin", Type: "http", URL: "https://admin.example.com/mcp", Headers: map[string]string{"Authorization": "Bearer ${secret:conn-admin}"}}
	if err := cfg.SaveConnection(admin); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SaveRole("ops", access.Role{Connections: []string{"admin"}, Write: access.Notify}); err != nil {
		t.Fatal(err)
	}
	if r := cfg.Role("ops"); r == nil || r.Critical != access.TOTP || r.Write != access.Notify || !cfg.FromApp("role", "ops") {
		t.Fatalf("ops: %+v", r)
	}
	if err := cfg.DeleteConnection("admin"); err == nil {
		t.Fatal("deleted a connection a role uses")
	}
	before, _ := os.ReadFile(path)
	if string(before) != yaml {
		t.Fatal("config.yaml was rewritten")
	}
	raw, _ := os.ReadFile(cfg.TeamPath())
	if !strings.Contains(string(raw), "${secret:conn-admin}") || strings.Contains(string(raw), "repos") {
		t.Fatalf("team.yaml:\n%s", raw)
	}

	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if again.Role("ops") == nil || len(again.ConnectionList()) != 2 || !again.FromApp("connection", "admin") || again.FromApp("role", "dev") {
		t.Fatal("team.yaml not merged on load")
	}
	if err := again.DeleteRole("ops"); err != nil {
		t.Fatal(err)
	}
	if err := again.DeleteConnection("admin"); err != nil {
		t.Fatal(err)
	}
	if third, err := Load(path); err != nil || third.Role("ops") != nil || len(third.ConnectionList()) != 1 {
		t.Fatalf("after delete: %v", err)
	}
}

func TestBrokenWindowRoleDoesNotStopMark(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	_ = os.MkdirAll(filepath.Join(home, "dev"), 0o700)
	data := filepath.Join(home, "data")
	_ = os.MkdirAll(data, 0o700)
	path := filepath.Join(home, "config.yaml")
	_ = os.WriteFile(path, []byte(accountsYAML+"data_dir: "+filepath.ToSlash(data)+"\r\n"), 0o600)
	_ = os.WriteFile(filepath.Join(data, "team.yaml"), []byte("roles:\n  ghost:\n    connections: [gone]\n"), 0o600)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Role("ghost") != nil {
		t.Fatal("a broken window role was kept")
	}
}
