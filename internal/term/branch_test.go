package term

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGitBranchReadsHead(t *testing.T) {
	repo := t.TempDir()
	sub := filepath.Join(repo, "a", "b")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(p, s string) {
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(repo, ".git", "HEAD"), "ref: refs/heads/feat/terminal\n")
	if b := gitBranch(sub); b != "feat/terminal" {
		t.Fatalf("branch from a subfolder: %q", b)
	}
	write(filepath.Join(repo, ".git", "HEAD"), "0123456789abcdef0123456789abcdef01234567\n")
	if b := gitBranch(repo); b != "0123456" {
		t.Fatalf("detached: %q", b)
	}

	// A worktree: .git is a file pointing at its own HEAD.
	wt, gd := t.TempDir(), t.TempDir()
	write(filepath.Join(gd, "HEAD"), "ref: refs/heads/fix/editor\n")
	write(filepath.Join(wt, ".git"), "gitdir: "+gd+"\n")
	if b := gitBranch(wt); b != "fix/editor" {
		t.Fatalf("worktree: %q", b)
	}

	if b := gitBranch(t.TempDir()); b != "" && b != gitBranch(os.TempDir()) {
		t.Fatalf("outside a repo: %q", b)
	}
}

func TestAccountFromPrompt(t *testing.T) {
	s := &Session{in: Info{Kind: "shell"}}
	if ev := s.applyOSC("1337;MarkAccount=personal;C:\\Users\\x\\.claude-personal"); ev != "account" {
		t.Fatalf("event %q", ev)
	}
	if s.in.Account != "personal" || s.in.ClaudeDir != `C:\Users\x\.claude-personal` {
		t.Fatalf("got %q %q", s.in.Account, s.in.ClaudeDir)
	}
	if ev := s.applyOSC("1337;MarkAccount=personal;C:\\Users\\x\\.claude-personal"); ev != "" {
		t.Fatalf("same account again: %q", ev)
	}
	if s.applyOSC("1337;MarkAccount=;"); s.in.Account != "default" {
		t.Fatalf("no account: %q", s.in.Account)
	}

	m := &Manager{DataDir: t.TempDir()}
	spec := m.RestoreSpec(SavedTab{Kind: "shell", Cwd: t.TempDir(), Account: "work", ClaudeDir: `C:\Users\x\.claude-work`}, 80, 24)
	want := map[string]bool{"CLAUDE_ACCOUNT=work": true, `CLAUDE_CONFIG_DIR=C:\Users\x\.claude-work`: true}
	for _, e := range spec.Env {
		delete(want, e)
	}
	if len(want) != 0 {
		t.Fatalf("restored env %v misses %v", spec.Env, want)
	}
}
