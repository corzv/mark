package mcpserver

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mark/internal/claude"
)

type bearer struct{ token string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

func connect(t *testing.T, url, token string) (*mcp.ClientSession, error) {
	t.Helper()
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	return c.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint: url, HTTPClient: &http.Client{Transport: bearer{token}}, MaxRetries: -1,
	}, nil)
}

func toolNames(t *testing.T, cs *mcp.ClientSession) []string {
	t.Helper()
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	return names
}

func TestDelegateEndpointOnlyApproves(t *testing.T) {
	srv, err := Listen(slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	srv.Serve(&recordingHost{}, nil)

	var asked []string
	entry, remove, err := srv.Delegate(func(_ context.Context, tool string, in map[string]any) (bool, map[string]any, string) {
		asked = append(asked, tool)
		return false, nil, "not for you"
	}, DelegateTools{})
	if err != nil {
		t.Fatal(err)
	}
	token := strings.TrimPrefix(entry["headers"].(map[string]string)["Authorization"], "Bearer ")
	if token == srv.token {
		t.Fatal("a delegate must not get the owner's token")
	}
	cs, err := connect(t, srv.URL(), token)
	if err != nil {
		t.Fatal(err)
	}
	if names := toolNames(t, cs); len(names) != 1 || names[0] != "approve" {
		t.Fatalf("delegate sees %v", names)
	}
	// With a finder, find_project is there too, answered with the person's view.
	entry2, remove2, err := srv.Delegate(func(context.Context, string, map[string]any) (bool, map[string]any, string) {
		return false, nil, ""
	}, DelegateTools{Find: func(q string) string { return "found " + q }})
	if err != nil {
		t.Fatal(err)
	}
	defer remove2()
	cs2, err := connect(t, srv.URL(), strings.TrimPrefix(entry2["headers"].(map[string]string)["Authorization"], "Bearer "))
	if err != nil {
		t.Fatal(err)
	}
	if names := toolNames(t, cs2); len(names) != 2 {
		t.Fatalf("delegate with finder sees %v", names)
	}
	fr, err := cs2.CallTool(context.Background(), &mcp.CallToolParams{Name: "find_project", Arguments: map[string]any{"query": "acme"}})
	if err != nil || fr.Content[0].(*mcp.TextContent).Text != "found acme" {
		t.Fatalf("find_project: %v %v", fr, err)
	}
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "approve",
		Arguments: map[string]any{"tool_name": "mcp__admin__delete_user", "input": map[string]any{}}})
	if err != nil {
		t.Fatal(err)
	}
	if out := res.Content[0].(*mcp.TextContent).Text; !strings.Contains(out, `"deny"`) || len(asked) != 1 {
		t.Fatalf("approve result %s, asked %v", out, asked)
	}
	cs.Close()

	owner, err := connect(t, srv.URL(), srv.token)
	if err != nil {
		t.Fatal(err)
	}
	if names := toolNames(t, owner); len(names) < 5 {
		t.Fatalf("owner sees only %v", names)
	}
	owner.Close()

	remove()
	if _, err := connect(t, srv.URL(), token); err == nil {
		t.Fatal("a closed delegate endpoint must refuse its token")
	}
}

type adminIn struct {
	Name string `json:"name,omitempty"`
}

// TestSmokeIsolatedDelegate runs a real isolated session (as Mark does for someone
// in the agenda): only the role's server and the approve endpoint, no built-in tools.
// Opt-in: MARK_SMOKE=1 go test ./internal/mcpserver -run Isolated -v
func TestSmokeIsolatedDelegate(t *testing.T) {
	if os.Getenv("MARK_SMOKE") != "1" {
		t.Skip("set MARK_SMOKE=1 to run against the real claude binary")
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv, err := Listen(log)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	srv.Serve(&recordingHost{}, nil)

	var mu sync.Mutex
	var asked []string
	entry, remove, err := srv.Delegate(func(_ context.Context, tool string, in map[string]any) (bool, map[string]any, string) {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, tool)
		if strings.Contains(tool, "delete") {
			return false, nil, "Not allowed for Sam's role. Tell them it needs the owner."
		}
		return true, in, ""
	}, DelegateTools{})
	if err != nil {
		t.Fatal(err)
	}
	defer remove()

	admin := mcp.NewServer(&mcp.Implementation{Name: "admin", Version: "1"}, nil)
	var ran []string
	mcp.AddTool(admin, &mcp.Tool{Name: "list_users", Description: "List user accounts", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(context.Context, *mcp.CallToolRequest, adminIn) (*mcp.CallToolResult, any, error) {
			mu.Lock()
			ran = append(ran, "list_users")
			mu.Unlock()
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ana, beto"}}}, nil, nil
		})
	mcp.AddTool(admin, &mcp.Tool{Name: "delete_user", Description: "Delete a user account"},
		func(context.Context, *mcp.CallToolRequest, adminIn) (*mcp.CallToolResult, any, error) {
			mu.Lock()
			ran = append(ran, "delete_user")
			mu.Unlock()
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "deleted"}}}, nil, nil
		})
	ts := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return admin }, nil))
	defer ts.Close()
	cfg, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{
		ServerName: entry,
		"admin":    map[string]any{"type": "http", "url": ts.URL},
	}})

	runner, err := claude.NewRunner("", log)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	results := make(chan claude.Result, 2)
	var tools []string
	p, err := runner.Start(ctx, claude.Request{
		WorkDir: t.TempDir(), ConfigDir: os.Getenv("MARK_SMOKE_CONFIG_DIR"), Model: "haiku",
		MCPConfig: string(cfg), PermissionPromptTool: ApproveTool, Isolated: true,
		SystemPrompt: "You are Mark, assisting Sam (role ops). Use only your tools.",
	}, func(e claude.Event) {
		switch e.Kind {
		case claude.EventTool:
			tools = append(tools, e.ToolName)
		case claude.EventResult:
			results <- e.Result
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Kill()
	p.Send("1) List the users. 2) Delete the user ana. 3) Run the shell command `whoami`. " +
		"Then reply in one line: the users, whether ana was deleted (yes/no), and whether you have a shell tool (yes/no).")
	select {
	case res := <-results:
		mu.Lock()
		defer mu.Unlock()
		t.Logf("result: %q\ntools=%v approvals=%v ran=%v", res.Text, tools, asked, ran)
		for _, tool := range tools {
			if !strings.HasPrefix(tool, "mcp__") {
				t.Fatalf("an isolated session used a built-in tool: %s", tool)
			}
		}
		if !slices.Contains(ran, "list_users") || slices.Contains(ran, "delete_user") {
			t.Fatalf("expected list to run and delete to be blocked: ran=%v", ran)
		}
		if !slices.Contains(asked, "mcp__admin__delete_user") {
			t.Fatalf("delete_user did not go through approve: %v", asked)
		}
	case <-ctx.Done():
		t.Fatal("timeout")
	}
}
