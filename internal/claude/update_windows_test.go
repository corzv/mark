//go:build windows

package claude

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// A half-written executable (as while Claude Code updates itself) is waited out.
func TestStartWaitsForAnUpdate(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "claude.exe")
	if err := os.WriteFile(exe, []byte("not a program yet"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command(exe).Start(); err == nil || !beingReplaced(err) {
		t.Fatalf("a broken exe must read as being replaced: %v", err)
	}
	oldTries, oldWait := StartRetries, StartRetryWait
	StartRetries, StartRetryWait = 2, 20*time.Millisecond
	defer func() { StartRetries, StartRetryWait = oldTries, oldWait }()
	r := &Runner{path: exe}
	start := time.Now()
	if _, err := r.Start(context.Background(), Request{WorkDir: t.TempDir()}, func(Event) {}); err == nil {
		t.Fatal("it never became a program")
	}
	if time.Since(start) < 40*time.Millisecond {
		t.Fatal("it must have retried")
	}
}
