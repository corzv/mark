package gitguard

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestScrubHeredoc(t *testing.T) {
	cmd := "git commit -m \"$(cat <<'EOF'\nfeat: add login\n\nBody line.\n\n🤖 Generated with [Claude Code](https://claude.com/claude-code)\n\nCo-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>\nEOF\n)\""
	got, changed := ScrubCommand(cmd)
	if !changed || strings.Contains(got, "Claude") || !strings.Contains(got, "Body line.") {
		t.Fatalf("changed=%v got:\n%s", changed, got)
	}
}

func TestScrubInline(t *testing.T) {
	got, changed := ScrubCommand(`git commit -m "fix: typo\n\nCo-Authored-By: Claude <noreply@anthropic.com>"`)
	if !changed || got != `git commit -m "fix: typo"` {
		t.Fatalf("got %q", got)
	}
}

func TestScrubLeavesOtherCommands(t *testing.T) {
	cmd := `echo "Co-Authored-By: Claude <noreply@anthropic.com>"`
	if got, changed := ScrubCommand(cmd); changed || got != cmd {
		t.Fatal("non-git command modified")
	}
}

// TestHookEndToEnd commits in a real repo through Mark's hooks and checks the
// trailer is gone and the repo's own hook still ran.
func TestHookEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	hooks := filepath.Join(root, "mark-hooks")
	repo := filepath.Join(root, "repo")
	if err := InstallHooks(hooks); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(append(os.Environ(),
			"GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@t"),
			Env(os.Environ(), hooks)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	os.MkdirAll(repo, 0o755)
	run("init", "-q")
	// The repo's own commit-msg hook leaves a marker file.
	own := "#!/bin/sh\necho ran > \"$(git rev-parse --show-toplevel)/own-hook-ran\"\n"
	os.WriteFile(filepath.Join(repo, ".git", "hooks", "commit-msg"), []byte(own), 0o755)
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a"), 0o644)
	run("add", ".")
	run("commit", "-q", "-m", "feat: x\n\nCo-Authored-By: Claude <noreply@anthropic.com>")

	msg := run("log", "-1", "--format=%B")
	if strings.Contains(msg, "Claude") || !strings.Contains(msg, "feat: x") {
		t.Fatalf("commit message not scrubbed: %q", msg)
	}
	if _, err := os.Stat(filepath.Join(repo, "own-hook-ran")); err != nil {
		t.Fatal("repo's own commit-msg hook did not run")
	}
}
