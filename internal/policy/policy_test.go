package policy

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEvaluate(t *testing.T) {
	p, err := New([]Rule{{Tool: `^Bash$`, Match: `\bterraform\s+apply\b`, Level: Deny}}, Allow)
	if err != nil {
		t.Fatal(err)
	}
	proj := t.TempDir()
	home, _ := os.UserHomeDir()
	cases := []struct {
		tool  string
		input map[string]any
		want  Level
	}{
		{"Bash", map[string]any{"command": "go test ./..."}, Allow},
		{"mcp__mark__update_mark", map[string]any{}, TOTP},
		{"mcp__mark__set_config", map[string]any{"setting": "terminal.shell"}, Ask},
		{"PowerShell", map[string]any{"command": `.\scripts\install.ps1`}, TOTP},
		{"Bash", map[string]any{"command": "cd x && pwsh -NoProfile -File scripts/install.ps1"}, TOTP},
		{"PowerShell", map[string]any{"command": `& "$HOME\.mark\bin\mark.exe" update`}, TOTP},
		{"Bash", map[string]any{"command": "go run ./cmd/mark update"}, TOTP},
		{"Bash", map[string]any{"command": "cat scripts/install.ps1"}, Allow},
		{"Bash", map[string]any{"command": "git commit -m 'docs: mark update'"}, Allow},
		{"Bash", map[string]any{"command": "rm -rf node_modules"}, TOTP},
		{"Bash", map[string]any{"command": "rm file.txt"}, Allow},
		{"Bash", map[string]any{"command": "git push origin main"}, Ask},
		{"Bash", map[string]any{"command": "git push --force origin main"}, TOTP},
		{"Bash", map[string]any{"command": "cd app && vercel deploy --prod"}, TOTP},
		{"Bash", map[string]any{"command": "vercel deploy"}, Allow},
		{"PowerShell", map[string]any{"command": "Remove-Item -Path dist -Recurse -Force"}, TOTP},
		{"Bash", map[string]any{"command": "terraform apply"}, Deny},
		{"mcp__supabase__execute_sql", map[string]any{"query": "select * from users"}, Allow},
		{"mcp__plugin_supabase_supabase__execute_sql", map[string]any{"query": "DELETE FROM users"}, TOTP},
		{"mcp__supabase__apply_migration", map[string]any{"name": "x"}, TOTP},
		{"mcp__github__delete_file", map[string]any{}, TOTP},
		{"mcp__gmail_personal__send_email", map[string]any{}, Ask},
		{"mcp__mark__send_message", map[string]any{}, Ask},
		{"mcp__claude_ai_Gmail__send_email", map[string]any{}, Ask},
		{"mcp__claude_ai_Slack__slack_send_message", map[string]any{}, Ask},
		{"mcp__claude_ai_Linear__create_comment", map[string]any{}, Allow},
		{"mcp__claude_ai_Google_Drive__delete_file", map[string]any{}, TOTP},
		{"mcp__claude_ai_Google_Calendar__list_events", map[string]any{}, Allow},
		{"Write", map[string]any{"file_path": filepath.Join(proj, "a.go")}, Allow},
		{"Edit", map[string]any{"file_path": filepath.Join(home, ".bashrc")}, Ask},
	}
	for _, c := range cases {
		if got := p.Evaluate(c.tool, c.input, proj); got.Level != c.want {
			t.Errorf("%s %v: got %s (%s), want %s", c.tool, c.input, got.Level, got.Reason, c.want)
		}
	}
}

func TestInvalidRule(t *testing.T) {
	if _, err := New([]Rule{{Tool: "(", Level: Ask}}, Allow); err == nil {
		t.Fatal("expected regex error")
	}
	if _, err := New([]Rule{{Tool: "x", Level: "maybe"}}, Allow); err == nil {
		t.Fatal("expected level error")
	}
}

func TestOwnerMergesFreely(t *testing.T) {
	p, err := New(nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if d := p.Evaluate("PowerShell", map[string]any{"command": "gh pr merge 21 -R acme/web --merge"}, ""); d.Level != Allow {
		t.Errorf("merge: %+v", d)
	}
	if d := p.Evaluate("Bash", map[string]any{"command": "git push origin feat"}, ""); d.Level != Ask {
		t.Errorf("push: %+v", d)
	}
}
