package bridge

import (
	"context"
	"strings"
	"sync"
	"testing"

	"mark/internal/access"
	"mark/internal/catalog"
	"mark/internal/connections"
	"mark/internal/mcpserver"
	"mark/internal/pending"
	"mark/internal/totp"
	"mark/internal/wa"
)

type fakeDelegates struct {
	mu      sync.Mutex
	approve map[int64]mcpserver.ApproveFunc
	conns   map[int64][]string
	closed  int
}

func (f *fakeDelegates) Open(id int64, conns []string, approve mcpserver.ApproveFunc) (string, []string, func(), error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.approve[id] = approve
	f.conns[id] = conns
	return `{"mcpServers":{}}`, nil, func() {
		f.mu.Lock()
		f.closed++
		f.mu.Unlock()
	}, nil
}

func (f *fakeDelegates) RefreshCatalog(context.Context, string) error { return nil }

func (f *fakeDelegates) fn(id int64) mcpserver.ApproveFunc {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.approve[id]
}

type fakeCatalog struct{}

func (fakeCatalog) Attrs(string) access.Attrs     { return access.Attrs{} }
func (fakeCatalog) Status(string) *catalog.Status { return nil }
func (h *harness) delegatesOf() *fakeDelegates    { return h.b.Delegates.(*fakeDelegates) }
func samText(text string) wa.Incoming {
	return wa.Incoming{From: "5215512345678", Kind: wa.KindText, Text: text}
}
func (h *harness) approveAs(id int64, tool string) bool { return h.call(id, tool, nil) }

func (h *harness) call(id int64, tool string, input map[string]any) bool {
	if input == nil {
		input = map[string]any{}
	}
	ok, _, _ := h.delegatesOf().fn(id)(context.Background(), tool, input)
	return ok
}

// freshCode returns a valid code with a new verifier: a real one accepts each
// 30-second code only once, and these tests use several in a row.
func (h *harness) freshCode(t *testing.T) string {
	h.b.mu.Lock()
	h.b.totpActive = totp.New(h.key)
	h.b.mu.Unlock()
	return h.code(t)
}

func newTeamHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	h.b.cfg.DataDir = t.TempDir()
	h.b.cfg.OwnerName = "Alex"
	h.b.cfg.Connections = []connections.Connection{{Name: "admin", Type: "http", URL: "http://x"}, {Name: "github", Type: "http", URL: "http://y"}}
	ops := &access.Role{Description: "operaciones", Connections: []string{"admin"}, Write: access.Notify}
	if err := ops.Prepare("ops"); err != nil {
		t.Fatal(err)
	}
	h.b.cfg.Roles = map[string]*access.Role{"ops": ops}
	h.b.Delegates = &fakeDelegates{approve: map[int64]mcpserver.ApproveFunc{}, conns: map[int64][]string{}}
	h.b.Catalog = fakeCatalog{}
	return h
}

// addSam puts Sam in the agenda with role ops and starts their session.
func (h *harness) addSam(t *testing.T) int64 {
	t.Helper()
	h.b.HandleIncoming(ownerText("/agenda add Sam +52 1 55 1234 5678 ops " + h.freshCode(t)))
	h.waitMsg(t, "con rol *ops*")
	p, err := h.b.Store.PersonByName("sam")
	if err != nil {
		t.Fatal(err)
	}
	if p.Phone != "525512345678" {
		t.Fatalf("phone not canonical: %s", p.Phone)
	}
	h.b.HandleIncoming(samText("crea la cuenta de Ana"))
	h.waitMsg(t, "[to 525512345678] echo: crea la cuenta de Ana")
	return p.ID
}

func TestAgendaNeedsCodeAndKnownRole(t *testing.T) {
	h := newTeamHarness(t)
	h.b.HandleIncoming(ownerText("/agenda add Sam 5215512345678 ops"))
	h.waitMsg(t, "falta tu código")
	h.b.HandleIncoming(ownerText("/agenda add Sam 5215512345678 admin " + h.freshCode(t)))
	h.waitMsg(t, `no existe el rol "admin"`)
	if people, _ := h.b.Store.People(); len(people) != 0 {
		t.Fatalf("nobody should be added: %v", people)
	}
}

func TestDelegateSessionIsIsolated(t *testing.T) {
	h := newTeamHarness(t)
	id := h.addSam(t)

	h.run.mu.Lock()
	req := h.run.reqs[len(h.run.reqs)-1]
	h.run.mu.Unlock()
	if !req.Isolated || req.PermissionPromptTool != mcpserver.ApproveTool {
		t.Fatalf("delegate session not isolated: %+v", req)
	}
	if req.WorkDir == h.b.cfg.Projects["mark"] || len(req.AddDirs) > 0 || req.AppendSystemPrompt != "" {
		t.Fatalf("delegate session reaches the owner's things: %+v", req)
	}
	if !strings.Contains(req.SystemPrompt, "Sam") || !strings.Contains(req.SystemPrompt, "admin") {
		t.Fatalf("system prompt: %s", req.SystemPrompt)
	}
	if got := h.delegatesOf().conns[id]; len(got) != 1 || got[0] != "admin" {
		t.Fatalf("connections: %v", got)
	}
	// Nothing of Sam's conversation went to the owner.
	h.msg.mu.Lock()
	defer h.msg.mu.Unlock()
	for _, m := range h.msg.sent {
		if !strings.HasPrefix(m, "[to ") && strings.Contains(m, "crea la cuenta") {
			t.Fatalf("delegate chat leaked to the owner: %s", m)
		}
	}
}

func TestDelegateApprovals(t *testing.T) {
	h := newTeamHarness(t)
	id := h.addSam(t)

	if !h.approveAs(id, "mcp__admin__list_users") {
		t.Fatal("a read must run")
	}
	if !h.approveAs(id, "mcp__admin__create_user") {
		t.Fatal("ops writes run (notify)")
	}
	h.waitMsg(t, "ℹ️ *Sam* (ops)")
	for _, tool := range []string{"Bash", "mcp__github__list_issues", "mcp__mark__send_message", "mcp__mark__list_secrets"} {
		if h.approveAs(id, tool) {
			t.Fatalf("%s must be denied", tool)
		}
	}

	// Critical: the owner's authenticator code, and the owner's turns don't cancel it.
	done := make(chan bool, 1)
	go func() { done <- h.approveAs(id, "mcp__admin__delete_user") }()
	h.waitMsg(t, "*Sam* (ops) · acción crítica")
	h.b.HandleIncoming(ownerText("hola"))
	h.waitMsg(t, "echo: hola")
	if n := len(h.b.pending.List(pending.Approval)); n != 1 {
		t.Fatalf("owner turn must not reject Sam's approval: %d open", n)
	}
	h.b.HandleIncoming(ownerText("si"))
	h.waitMsg(t, "necesito el código")
	h.b.HandleIncoming(ownerText(h.freshCode(t)))
	if !<-done {
		t.Fatal("approved with the code")
	}
}

func TestSuspendCutAndKill(t *testing.T) {
	h := newTeamHarness(t)
	id := h.addSam(t)

	h.b.HandleIncoming(ownerText("/cut admin"))
	h.waitMsg(t, "Corté *admin*")
	if len(h.b.delegateSessions()) != 0 {
		t.Fatal("/cut must stop sessions using the connection")
	}
	h.b.HandleIncoming(samText("lista usuarios"))
	h.waitMsg(t, "echo: lista usuarios")
	if got := h.delegatesOf().conns[id]; len(got) != 0 {
		t.Fatalf("cut connection still handed out: %v", got)
	}
	if h.approveAs(id, "mcp__admin__list_users") {
		t.Fatal("cut connection must be denied")
	}
	h.b.HandleIncoming(ownerText("/uncut admin " + h.freshCode(t)))
	h.waitMsg(t, "vuelve a estar disponible")

	h.b.HandleIncoming(ownerText("/suspend Sam"))
	h.waitMsg(t, "*Sam* suspendido")
	if h.approveAs(id, "mcp__admin__list_users") {
		t.Fatal("a suspended person can't act")
	}
	h.b.HandleIncoming(samText("hola?"))
	h.waitMsg(t, "💬 *Sam*")

	h.b.HandleIncoming(ownerText("/resume Sam " + h.freshCode(t)))
	h.waitMsg(t, "*Sam* reactivado")
	h.b.HandleIncoming(samText("sigo aquí"))
	h.waitMsg(t, "echo: sigo aquí")
	h.b.HandleIncoming(ownerText("/kill"))
	h.waitMsg(t, "Detenido")
	if len(h.b.delegateSessions()) != 0 {
		t.Fatal("/kill must stop the team's sessions")
	}
	h.b.HandleIncoming(samText("otra cosa"))
	h.waitMsg(t, "Mark está en pausa")
}

func TestRepeatedDenialsSuspend(t *testing.T) {
	h := newTeamHarness(t)
	id := h.addSam(t)
	for range maxDenials {
		h.approveAs(id, "Bash")
	}
	h.waitMsg(t, "Suspendí a *Sam* automáticamente")
	if p, _ := h.b.Store.PersonByName("Sam"); !p.Suspended {
		t.Fatal("Sam should be suspended")
	}
}

func TestPlainContactGivesNoAccess(t *testing.T) {
	h := newTeamHarness(t)
	h.b.HandleIncoming(ownerText("/agenda add Sam +52 1 55 1234 5678"))
	h.waitMsg(t, "como contacto")
	p, err := h.b.Store.PersonByName("Sam")
	if err != nil || p.Role != "" || p.Phone != "525512345678" {
		t.Fatalf("contact: %+v %v", p, err)
	}
	n := len(h.run.reqs)
	h.b.HandleIncoming(samText("borra todo"))
	h.waitMsg(t, "borra todo") // forwarded to the owner
	if len(h.run.reqs) != n {
		t.Fatal("a plain contact started a session")
	}
	if _, err := h.b.SavePerson("Sam", p.Phone, "ops", ""); err == nil {
		t.Fatal("gave a role without the code")
	}
	if _, err := h.b.SavePerson("Sam", p.Phone, "ops", h.freshCode(t)); err != nil {
		t.Fatal(err)
	}
	if _, err := h.b.SavePerson("Sam", p.Phone, "ninguno", ""); err != nil {
		t.Fatal("taking a role away should not need the code:", err)
	}
	if _, err := h.b.SavePerson("Ana López", "+52 55 8765 4321", "", ""); err != nil {
		t.Fatal("names with spaces from the window:", err)
	}
}
