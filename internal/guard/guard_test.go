package guard

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func testGuard(t *testing.T) (*Guard, string) {
	t.Helper()
	home := t.TempDir()
	data := filepath.Join(home, ".mark")
	project := filepath.Join(home, "Documents", "proj")
	return New(Config{Deny: []string{"~/secret-stuff"}}, home, data, filepath.Join(data, "inbox"), []string{project}), home
}

func TestCheckPath(t *testing.T) {
	g, home := testGuard(t)
	cases := []struct {
		path string
		want Verdict
	}{
		{filepath.Join(home, ".ssh", "id_ed25519"), Block},
		{filepath.Join(home, ".mark", "config.yaml"), Block},
		{filepath.Join(home, ".mark", "inbox", "photo.jpg"), Pass},
		{filepath.Join(home, "AppData", "Local", "Google", "Chrome", "User Data", "Default", "Cookies"), Block},
		{filepath.Join(home, "secret-stuff", "a.txt"), Block},
		{filepath.Join(home, "Downloads", "invoice.pdf"), Ask},
		{filepath.Join(home, "Documents", "notes.txt"), Ask},
		{filepath.Join(home, "Documents", "proj", "main.go"), Pass},
		{filepath.Join(home, "Documents", "proj", "..", "other.txt"), Ask},
		{filepath.Join(home, "dev", "app", "main.go"), Pass},
		{filepath.Join(home, ".npmrc"), Block},
		{filepath.Join(home, "dev", "app", ".npmrc"), Pass},
	}
	for _, c := range cases {
		if got := g.CheckPath(c.path, ""); got.Verdict != c.want {
			t.Errorf("CheckPath(%s) = %v (%s), want %v", c.path, got.Verdict, got.Reason, c.want)
		}
	}
	if got := g.CheckPath(".ssh/config", home); got.Verdict != Block {
		t.Errorf("relative path resolved against cwd: got %v", got.Verdict)
	}
}

func TestCheckCommand(t *testing.T) {
	g, home := testGuard(t)
	cases := []struct {
		cmd  string
		want Verdict
	}{
		{"cat ~/.ssh/id_rsa", Block},
		{"type %USERPROFILE%\\.ssh\\config", Block},
		{"Get-Content $env:USERPROFILE\\.aws\\credentials", Block},
		{"cat " + filepath.Join(home, ".mark", "config.yaml"), Block},
		{"ls ~/.mark/inbox", Pass},
		{"gh auth token", Block},
		{"ls ~/Downloads", Ask},
		{"cd ~/Documents/proj && go test ./...", Pass},
		{"go test ./...", Pass},
		{"git push origin main", Pass},
		{"ls ~/Downloadsfolder", Pass}, // not the folder itself
		{"cat .npmrc", Pass},
	}
	for _, c := range cases {
		if got := g.CheckCommand(c.cmd); got.Verdict != c.want {
			t.Errorf("CheckCommand(%q) = %v (%s), want %v", c.cmd, got.Verdict, got.Reason, c.want)
		}
	}
}

func TestCheckTools(t *testing.T) {
	g, home := testGuard(t)
	if r := g.Check("Read", map[string]any{"file_path": filepath.Join(home, ".ssh", "id_rsa")}, ""); r.Verdict != Block {
		t.Fatalf("Read of a key: %v", r.Verdict)
	}
	if r := g.Check("Grep", map[string]any{"pattern": "token", "path": filepath.Join(home, ".aws")}, ""); r.Verdict != Block {
		t.Fatalf("Grep in ~/.aws: %v", r.Verdict)
	}
	if r := g.Check("Glob", map[string]any{"pattern": "~/.ssh/*"}, ""); r.Verdict != Block {
		t.Fatalf("Glob of ~/.ssh: %v", r.Verdict)
	}
	if r := g.Check("mcp__github__search_code", map[string]any{"query": ".ssh id_rsa"}, ""); r.Verdict != Pass {
		t.Fatalf("MCP tool text is not a path: %v", r.Verdict)
	}
}

func TestRunHook(t *testing.T) {
	g, home := testGuard(t)
	run := func(ev HookInput) map[string]any {
		raw, _ := json.Marshal(ev)
		var out bytes.Buffer
		if err := g.RunHook(bytes.NewReader(raw), &out); err != nil {
			t.Fatal(err)
		}
		if out.Len() == 0 {
			return nil
		}
		var m map[string]any
		if err := json.Unmarshal(out.Bytes(), &m); err != nil {
			t.Fatalf("hook output is not JSON: %q", out.String())
		}
		return m["hookSpecificOutput"].(map[string]any)
	}
	if got := run(HookInput{ToolName: "Read", ToolInput: map[string]any{"file_path": filepath.Join(home, ".ssh", "id_rsa")}}); got["permissionDecision"] != "deny" {
		t.Fatalf("expected deny, got %v", got)
	}
	if got := run(HookInput{ToolName: "Read", ToolInput: map[string]any{"file_path": filepath.Join(home, "Downloads", "a.pdf")}}); got["permissionDecision"] != "ask" {
		t.Fatalf("expected ask, got %v", got)
	}
	if got := run(HookInput{ToolName: "Read", ToolInput: map[string]any{"file_path": filepath.Join(home, "dev", "a.go")}}); got != nil {
		t.Fatalf("expected no output, got %v", got)
	}
	var out bytes.Buffer
	_ = g.RunHook(strings.NewReader("not json"), &out)
	if !strings.Contains(out.String(), `"deny"`) {
		t.Fatalf("bad input must fail closed: %s", out.String())
	}
}

func TestHookSettings(t *testing.T) {
	s := HookSettings(`C:\Program Files\Mark\mark.exe`, "hook", "pre-tool-use")
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s, `\"C:/Program Files/Mark/mark.exe\" \"hook\" \"pre-tool-use\"`) {
		t.Fatalf("unexpected command: %s", s)
	}
}

func TestDisabled(t *testing.T) {
	home := t.TempDir()
	g := New(Config{Disabled: true}, home, "", "", nil)
	if r := g.CheckPath(filepath.Join(home, ".ssh", "id_rsa"), ""); r.Verdict != Pass {
		t.Fatal("a disabled guard must pass everything")
	}
}

func TestAnyClaudeLoginIsBlocked(t *testing.T) {
	home := t.TempDir()
	g := New(Config{}, home, "", "", []string{filepath.Join(home, "dev")})
	for _, p := range []string{filepath.Join(home, ".claude-new", ".credentials.json"), filepath.Join(home, "dev", "x", ".claude.json")} {
		if r := g.CheckPath(p, ""); r.Verdict != Block {
			t.Errorf("%s: %+v", p, r)
		}
	}
	if r := g.CheckCommand("type ~/.claude-new/.claude.json"); r.Verdict != Block {
		t.Errorf("command: %+v", r)
	}
}
