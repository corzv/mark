package mcpserver

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"mark/internal/claude"
)

func low(s string) string { return strings.ToLower(s) }

type recordingHost struct {
	mu        sync.Mutex
	approvals []string
	questions []string
}

func (h *recordingHost) Approve(_ context.Context, tool string, input map[string]any) (bool, map[string]any, string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.approvals = append(h.approvals, tool)
	if cmd, _ := input["command"].(string); strings.Contains(cmd, "forbidden") {
		return false, nil, "the owner said no"
	}
	return true, input, ""
}

func (h *recordingHost) Ask(_ context.Context, q string, opts []string) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.questions = append(h.questions, q+" "+strings.Join(opts, "/"))
	return "blue", nil
}

func (h *recordingHost) SendFile(context.Context, string, string) error { return nil }
func (h *recordingHost) SendVoice(context.Context, string) error        { return nil }
func (h *recordingHost) SendMessage(context.Context, string, string) (string, error) {
	return "sent", nil
}
func (h *recordingHost) RecentMessages(context.Context, string, int) (string, error) { return "", nil }
func (h *recordingHost) ShowOnScreen(context.Context, string) error                  { return nil }
func (h *recordingHost) ListSecrets(context.Context) ([]string, error)               { return nil, nil }
func (h *recordingHost) WriteSecretEnv(context.Context, string, string, string) (string, error) {
	return "", nil
}

// TestSmokeClaudeUsesMarkTools checks, with the real Claude Code, that tool calls are
// routed through the approve tool, denials are respected, and ask_user works.
// Opt-in: MARK_SMOKE=1 MARK_SMOKE_CONFIG_DIR=... go test ./internal/mcpserver -v
func TestSmokeClaudeUsesMarkTools(t *testing.T) {
	if os.Getenv("MARK_SMOKE") != "1" {
		t.Skip("set MARK_SMOKE=1 to run against the real claude binary")
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv, err := Listen(log)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	host := &recordingHost{}
	srv.Serve(host, nil)

	runner, err := claude.NewRunner("", log)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	results := make(chan claude.Result, 4)
	p, err := runner.Start(ctx, claude.Request{
		WorkDir:              t.TempDir(),
		ConfigDir:            os.Getenv("MARK_SMOKE_CONFIG_DIR"),
		MCPConfig:            srv.MCPConfig(),
		PermissionPromptTool: ApproveTool,
		AllowedTools:         []string{AskTool},
		DisallowedTools:      []string{"AskUserQuestion"},
	}, func(e claude.Event) {
		if e.Kind == claude.EventResult {
			results <- e.Result
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Kill()

	p.Send("Do these steps in order using the Bash tool: 1) run `mkdir mark-dir && echo mark-ok`. 2) run `mkdir forbidden-dir`. " +
		"3) call the mcp__mark__ask_user tool asking which color I want, with options red and blue. " +
		"Finally reply with one line: the output of step 1, whether step 2 was allowed (yes/no), and the color.")
	select {
	case res := <-results:
		t.Logf("result: %q", res.Text)
		host.mu.Lock()
		defer host.mu.Unlock()
		t.Logf("approvals=%v questions=%v", host.approvals, host.questions)
		if len(host.approvals) < 2 || host.approvals[0] != "Bash" || !strings.Contains(low(res.Text), "no") {
			t.Fatalf("Bash calls were not routed through approve: %v", host.approvals)
		}
		if len(host.questions) == 0 {
			t.Fatal("ask_user was not called")
		}
		if !strings.Contains(low(res.Text), "mark-ok") || !strings.Contains(low(res.Text), "blue") {
			t.Fatalf("unexpected final answer: %q", res.Text)
		}
	case <-ctx.Done():
		t.Fatal("timeout")
	}
}
