package claude

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"
)

func TestHandleLine(t *testing.T) {
	lines := []string{
		`{"type":"system","subtype":"hook_started","session_id":"s1"}`,
		`{"type":"system","subtype":"init","session_id":"s1"}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"hola"},{"type":"tool_use","name":"Bash","input":{"command":"go test ./...\nmore"}}]}}`,
		`{"type":"assistant","parent_tool_use_id":"tu_1","message":{"content":[{"type":"text","text":"subagent chatter"}]}}`,
		`{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","unifiedWindows":{"five_hour":{"utilization":0.03,"resetsAt":1797172800}}}}`,
		`not json`,
		`{"type":"result","subtype":"success","result":"hola","session_id":"s1","total_cost_usd":0.16,"is_error":false,"num_turns":1}`,
	}
	var got []Event
	var res Result
	final := false
	for _, l := range lines {
		if r, ok := handleLine([]byte(l), func(e Event) { got = append(got, e) }); ok {
			res, final = r, true
		}
	}
	if !final || res.SessionID != "s1" || res.Text != "hola" || res.CostUSD != 0.16 {
		t.Fatalf("bad result: final=%v %+v", final, res)
	}
	if len(got) != 4 {
		t.Fatalf("want 4 events (init, text, tool, rate), got %d: %+v", len(got), got)
	}
	if got[2].ToolSummary != "Bash: go test ./... …" {
		t.Fatalf("tool summary %q", got[2].ToolSummary)
	}
	if got[3].RateLimit.Windows["five_hour"].Utilization != 0.03 {
		t.Fatalf("rate %+v", got[3].RateLimit)
	}
}

func TestBuildEnvOverridesAccount(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "/wrong")
	env := strings.Join(buildEnv("/right"), "\n")
	if strings.Contains(env, "/wrong") || !strings.Contains(env, "CLAUDE_CONFIG_DIR=/right") {
		t.Fatal("CLAUDE_CONFIG_DIR not overridden")
	}
}

// TestSmokeRealClaude runs the real Claude Code. Opt-in:
//
//	MARK_SMOKE=1 MARK_SMOKE_CONFIG_DIR=... go test ./internal/claude -run Smoke -v
func TestSmokeRealClaude(t *testing.T) {
	if os.Getenv("MARK_SMOKE") != "1" {
		t.Skip("set MARK_SMOKE=1 to run against the real claude binary")
	}
	r, err := NewRunner("", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	events := make(chan Event, 100)
	req := Request{
		WorkDir:            t.TempDir(),
		ConfigDir:          os.Getenv("MARK_SMOKE_CONFIG_DIR"),
		AppendSystemPrompt: "Multi-line\nsystem prompt with \"quotes\" & symbols.",
		DisallowedTools:    []string{"AskUserQuestion"},
	}
	start := func(req Request) Process {
		p, err := r.Start(ctx, req, func(e Event) { events <- e })
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	awaitResult := func() (Result, []string) {
		var texts []string
		for {
			select {
			case e := <-events:
				switch e.Kind {
				case EventText:
					texts = append(texts, e.Text)
				case EventResult:
					return e.Result, texts
				}
			case <-ctx.Done():
				t.Fatal("timeout waiting for result")
			}
		}
	}

	p := start(req)
	if err := p.Send("Reply with exactly two short paragraphs: first 'uno', then 'dos'. No tools."); err != nil {
		t.Fatal(err)
	}
	res, texts := awaitResult()
	t.Logf("turn1 session=%s cost=%.4f duration=%s texts=%q", res.SessionID, res.CostUSD, res.Duration, texts)

	// Same process, second turn.
	p.Send("Now say only 'tres'.")
	res2, _ := awaitResult()
	t.Logf("turn2 %q", res2.Text)
	p.Close()
	<-p.Done()
	if err := p.Err(); err != nil {
		t.Fatalf("graceful close returned %v", err)
	}

	// New process resuming the session keeps the context.
	req.SessionID = res.SessionID
	p2 := start(req)
	p2.Send("What was the second word you said in your first reply? One word.")
	res3, _ := awaitResult()
	p2.Kill()
	<-p2.Done()
	t.Logf("resume answer=%q err=%v", res3.Text, p2.Err())
	if !strings.Contains(strings.ToLower(res3.Text), "dos") {
		t.Fatalf("resume lost context: %q", res3.Text)
	}
	if p2.Err() != ErrKilled {
		t.Fatalf("want ErrKilled, got %v", p2.Err())
	}
}

func TestBuildArgsIsolated(t *testing.T) {
	args := strings.Join(buildArgs(Request{Isolated: true, SystemPrompt: "only this", Settings: `{"hooks":{}}`}), "\x00")
	for _, want := range []string{"--restricted", "--strict-mcp-config", "--tools\x00\x00", "--system-prompt\x00only this", "--settings\x00{\"hooks\":{}}"} {
		if !strings.Contains(args+"\x00", want) {
			t.Fatalf("missing %q in %q", want, args)
		}
	}
	if strings.Contains(strings.Join(buildArgs(Request{}), " "), "--restricted") {
		t.Fatal("owner sessions are not restricted")
	}
	tools := strings.Join(buildArgs(Request{Isolated: true, Tools: []string{"Read", "Bash"}, AppendSystemPrompt: "x"}), "\x00")
	for _, want := range []string{"--tools\x00Read,Bash", "--system-prompt-snapshot\x00off"} {
		if !strings.Contains(tools, want) {
			t.Fatalf("missing %q in %q", want, tools)
		}
	}
}
