package catalog

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mark/internal/access"
)

type noIn struct{}

func TestRefreshReadsAnnotations(t *testing.T) {
	f := false
	server := mcp.NewServer(&mcp.Implementation{Name: "admin", Version: "1"}, nil)
	handler := func(context.Context, *mcp.CallToolRequest, noIn) (*mcp.CallToolResult, any, error) {
		return nil, nil, nil
	}
	mcp.AddTool(server, &mcp.Tool{Name: "list_users", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, handler)
	mcp.AddTool(server, &mcp.Tool{Name: "create_user", Annotations: &mcp.ToolAnnotations{DestructiveHint: &f, IdempotentHint: true}}, handler)
	mcp.AddTool(server, &mcp.Tool{Name: "sync_everything"}, handler)
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer t0k" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	}))
	defer ts.Close()

	c := New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	entry := map[string]any{"type": "http", "url": ts.URL, "headers": map[string]string{"Authorization": "Bearer t0k"}}
	if err := c.Refresh(context.Background(), "admin", entry); err != nil {
		t.Fatal(err)
	}
	if a := c.Attrs("mcp__admin__list_users"); !a.Annotated || !a.ReadOnly {
		t.Fatalf("list_users: %+v", a)
	}
	if e := access.Classify("mcp__admin__create_user", c.Attrs("mcp__admin__create_user")); e != access.Write {
		t.Fatalf("create_user effect %s", e)
	}
	st := c.Status("admin")
	if st == nil || len(st.Tools) != 3 {
		t.Fatalf("status: %+v", st)
	}
	sum := Summary("admin", st, false)
	if !strings.Contains(sum, "list_users[RW]") || !strings.Contains(sum, "create_user[IW]") || !strings.Contains(sum, "2 con anotaciones") {
		t.Fatalf("summary: %s", sum)
	}

	// A failed refresh keeps what was known.
	bad := map[string]any{"type": "http", "url": ts.URL}
	if err := c.Refresh(context.Background(), "admin", bad); err == nil {
		t.Fatal("expected an auth error")
	}
	if st := c.Status("admin"); st.Err == "" || len(st.Tools) != 3 {
		t.Fatalf("after failure: %+v", st)
	}
}
