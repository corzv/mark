package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const accountsYAML = "owner_phone: \"5215512345678\"\r\n" +
	"# Claude accounts\r\n" +
	"claude:\r\n" +
	"  default_account: personal\r\n" +
	"  accounts:\r\n" +
	"    personal:\r\n" +
	"      config_dir: ~/.claude-personal   # the main one\r\n" +
	"\r\n" +
	"    # work laptop login\r\n" +
	"    work:\r\n" +
	"      config_dir: ~/.claude-work\r\n" +
	"  allowed_tools: []\r\n" +
	"\r\n" +
	"projects:\r\n" +
	"  dev: ~/dev\r\n" +
	"default_project: dev\r\n"

func TestAddAndRemoveAccount(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	_ = os.MkdirAll(filepath.Join(home, "dev"), 0o700)
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(accountsYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.AddAccount("Bad Name", ""); err == nil {
		t.Fatal("a name with spaces was accepted")
	}
	if err := cfg.AddAccount("work", ""); err == nil {
		t.Fatal("a duplicate name was accepted")
	}
	if err := cfg.AddAccount("side", ""); err != nil {
		t.Fatal(err)
	}
	if acc, ok := cfg.Account("side"); !ok || acc.ConfigDir != filepath.Join(home, ".claude-side") {
		t.Fatalf("side: %+v %v", acc, ok)
	}
	if fi, err := os.Stat(filepath.Join(home, ".claude-side")); err != nil || !fi.IsDir() {
		t.Fatal("the account's folder was not created")
	}
	raw, _ := os.ReadFile(path)
	got := string(raw)
	for _, want := range []string{"# Claude accounts\r\n", "# the main one\r\n", "    # work laptop login\r\n",
		"      config_dir: ~/.claude-work\r\n    side:\r\n      config_dir: ~/.claude-side\r\n  allowed_tools: []\r\n"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Count(got, "\n") != strings.Count(got, "\r\n") {
		t.Fatal("line endings changed")
	}
	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if names := again.AccountNames(); strings.Join(names, ",") != "personal,side,work" {
		t.Fatalf("reloaded: %v", names)
	}

	if err := cfg.RemoveAccount("personal"); err == nil {
		t.Fatal("removed the default account")
	}
	if err := cfg.RemoveAccount("work"); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(path)
	got = string(raw)
	if strings.Contains(got, "claude-work") || !strings.Contains(got, "side:") || !strings.Contains(got, "# the main one") {
		t.Fatalf("after remove:\n%s", got)
	}
	if _, err := Load(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".bak"); err != nil {
		t.Fatal("no backup")
	}
}

func TestDiscoverAndLogin(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	mk := func(dir string, signed bool) {
		_ = os.MkdirAll(filepath.Join(home, dir), 0o700)
		if signed {
			_ = os.WriteFile(filepath.Join(home, dir, ".credentials.json"), []byte("{}"), 0o600)
			_ = os.WriteFile(filepath.Join(home, dir, ".claude.json"), []byte(`{"oauthAccount":{"emailAddress":"you@company.com","organizationName":"Acme"}}`), 0o600)
		}
	}
	mk(".claude-personal", true)
	mk(".claude-sam", true)
	mk(".claude-empty", false)
	cfg := &Config{Claude: Claude{Accounts: map[string]Account{"personal": {ConfigDir: filepath.Join(home, ".claude-personal")}}}}
	found := cfg.DiscoverAccounts()
	if len(found) != 1 || found[0].Name != "sam" || found[0].Dir != "~/.claude-sam" || found[0].Email != "you@company.com" {
		t.Fatalf("found: %+v", found)
	}
	if l := AccountLogin(filepath.Join(home, ".claude-empty")); l.SignedIn {
		t.Fatal("an empty folder looks signed in")
	}
}
