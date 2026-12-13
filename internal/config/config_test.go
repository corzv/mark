package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestExampleConfigLoads keeps config.example.yaml valid.
func TestExampleConfigLoads(t *testing.T) {
	raw, err := os.ReadFile("../../config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	// Point the example project at a directory that exists on any machine.
	text := strings.Replace(string(raw), "mark: ~/dev/mark", "mark: "+filepath.ToSlash(dir), 1)
	path := filepath.Join(dir, "config.yaml")
	os.WriteFile(path, []byte(text), 0o600)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.OwnerPhone != "5215512345678" || cfg.Contacts["alex"] != "5215511111111" {
		t.Fatalf("owner/contacts: %+v", cfg)
	}
	if cfg.Chat.ProgressInterval != 20*time.Second || cfg.Permissions.Timeout != 10*time.Minute {
		t.Fatalf("durations not parsed: %+v %+v", cfg.Chat, cfg.Permissions)
	}
	if cfg.Voice.TTSVoice != "es-MX-DaliaNeural" || !strings.HasSuffix(filepath.ToSlash(cfg.Voice.WhisperCLI), "Release/whisper-cli.exe") {
		t.Fatalf("voice: %+v", cfg.Voice)
	}
}

func TestInvalidConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	os.WriteFile(path, []byte("owner_phone: abc\nclaude: {default_account: x}\nprojects: {}\n"), 0o600)
	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "owner_phone") || !strings.Contains(err.Error(), "claude.accounts") {
		t.Fatalf("expected validation errors, got %v", err)
	}
}
