package access

import (
	"testing"

	"mark/internal/policy"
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

func role(t *testing.T, r Role) *Role {
	t.Helper()
	if err := r.Prepare("test"); err != nil {
		t.Fatal(err)
	}
	return &r
}

func TestDecide(t *testing.T) {
	ops := role(t, Role{Connections: []string{"admin"}, Write: Notify, Tools: []Override{
		{Tool: `__suspend_user$`, Level: Owner, Reason: "suspende una cuenta"},
	}})
	dev := role(t, Role{Connections: []string{"github", "vercel"}, Tools: []Override{
		{Tool: `^mcp__vercel__deploy`, Match: `"target":"staging"`, Level: Allow},
	}})
	cut := func(c string) bool { return c == "vercel" }

	cases := []struct {
		name string
		r    *Role
		q    Request
		want Level
	}{
		{"read is free", ops, Request{Tool: "mcp__admin__list_users"}, Allow},
		{"write notifies for ops", ops, Request{Tool: "mcp__admin__create_user"}, Notify},
		{"critical needs totp by default", ops, Request{Tool: "mcp__admin__delete_user"}, TOTP},
		{"override", ops, Request{Tool: "mcp__admin__suspend_user"}, Owner},
		{"other connection", ops, Request{Tool: "mcp__github__list_issues"}, Deny},
		{"built-in tool", ops, Request{Tool: "Bash"}, Deny},
		{"mark's own tools", ops, Request{Tool: "mcp__mark__send_message"}, Deny},
		{"write asks owner by default", dev, Request{Tool: "mcp__github__create_pull_request"}, Owner},
		{"staging deploy allowed", dev, Request{Tool: "mcp__vercel__deploy", Input: map[string]any{"target": "staging"}}, Allow},
		{"prod deploy is critical", dev, Request{Tool: "mcp__vercel__deploy", Input: map[string]any{"target": "production"}}, TOTP},
		{"cut connection", dev, Request{Tool: "mcp__vercel__list_deployments", Cut: cut}, Deny},
		{"owner rule raises", ops, Request{Tool: "mcp__admin__create_user", OwnerRule: policy.Decision{Level: policy.TOTP, Reason: "x"}}, TOTP},
		{"owner rule never lowers", ops, Request{Tool: "mcp__admin__delete_user", OwnerRule: policy.Decision{Level: policy.Ask}}, TOTP},
	}
	for _, c := range cases {
		if got := c.r.Decide(c.q); got.Level != c.want {
			t.Errorf("%s: level %s (%s), want %s", c.name, got.Level, got.Reason, c.want)
		}
	}
}

func TestPrepareRejectsBadRoles(t *testing.T) {
	if err := (&Role{}).Prepare("empty"); err == nil {
		t.Fatal("a role without connections must be rejected")
	}
	if err := (&Role{Connections: []string{"x"}, Write: "maybe"}).Prepare("bad"); err == nil {
		t.Fatal("an unknown level must be rejected")
	}
}
