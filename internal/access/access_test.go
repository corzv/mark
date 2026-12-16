package access

import (
	"testing"
)

func ptr(b bool) *bool { return &b }

func TestClassify(t *testing.T) {
	cases := []struct {
		tool  string
		attrs Attrs
		want  Effect
	}{
		{"mcp__github__list_issues", Attrs{}, Read},
		{"mcp__github__get_me", Attrs{}, Read},
		{"mcp__github__create_pull_request", Attrs{}, Write},
		{"mcp__github__merge_pull_request", Attrs{}, Critical},
		{"mcp__vercel__deployProject", Attrs{}, Critical},
		{"mcp__admin__createUser", Attrs{}, Write},
		{"mcp__admin__delete_user", Attrs{}, Critical},
		// Annotations win for unknown verbs…
		{"mcp__x__sync_records", Attrs{Annotated: true, ReadOnly: true}, Read},
		{"mcp__x__sync_records", Attrs{Annotated: true, Destructive: ptr(true)}, Critical},
		{"mcp__x__sync_records", Attrs{Annotated: true, Destructive: ptr(false)}, Write},
		// …but a critical name can't be labelled harmless.
		{"mcp__x__delete_project", Attrs{Annotated: true, ReadOnly: true}, Critical},
		// Annotated, not read-only, destructiveness unknown: never a read.
		{"mcp__x__get_or_create", Attrs{Annotated: true}, Write},
	}
	for _, c := range cases {
		if got := Classify(c.tool, c.attrs); got != c.want {
			t.Errorf("Classify(%s, %+v) = %s, want %s", c.tool, c.attrs, got, c.want)
		}
	}
}

func TestConnectionAndName(t *testing.T) {
	if c := Connection("mcp__admin_panel__create_user"); c != "admin_panel" {
		t.Fatalf("connection = %q", c)
	}
	if n := ToolName("mcp__admin_panel__create_user"); n != "create_user" {
		t.Fatalf("name = %q", n)
	}
	if c := Connection("Bash"); c != "" {
		t.Fatalf("built-in tool has connection %q", c)
	}
}
