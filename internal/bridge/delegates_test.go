package bridge

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	otptotp "github.com/pquerna/otp/totp"

	"mark/internal/access"
	"mark/internal/catalog"
	"mark/internal/connections"
	"mark/internal/grants"
	"mark/internal/mcpserver"
	"mark/internal/secret"
	"mark/internal/store"
	"mark/internal/totp"
	"mark/internal/wa"
)

type fakeDelegates struct {
	mu      sync.Mutex
	approve map[int64]mcpserver.ApproveFunc
	conns   map[int64][]string
	closed  int
}

func (f *fakeDelegates) Open(id int64, conns []string, approve mcpserver.ApproveFunc, _ mcpserver.DelegateTools) (string, []string, func(), error) {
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

// samCode is a valid code of Sam's own authenticator, step steps from now.
func (h *harness) samCode(t *testing.T, id int64, step int) string {
	t.Helper()
	sec, err := h.b.Vault.Get(personSecretName(id))
	if err != nil {
		t.Fatal(err)
	}
	c, err := otptotp.GenerateCode(sec, time.Now().Add(time.Duration(step)*30*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func newTeamHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	h.b.cfg.DataDir = t.TempDir()
	h.b.cfg.OwnerName = "Alex"
	h.b.cfg.Connections = []connections.Connection{{Name: "admin", Type: "http", URL: "http://x"}, {Name: "github", Type: "http", URL: "http://y"}}
	h.b.Delegates = &fakeDelegates{approve: map[int64]mcpserver.ApproveFunc{}, conns: map[int64][]string{}}
	h.b.Catalog = fakeCatalog{}
	v, err := secret.OpenVault(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h.b.Vault = v
	h.b.GrantsEnv = func() grants.Env {
		return grants.Env{Owner: grants.Owner{GitHub: "alexgh", Vercel: "alexv"}, RepoOf: func(string) string { return "acme/web" }}
	}
	return h
}

// addSam puts Sam in the agenda, gives them grants and sends the onboarding.
func (h *harness) addSam(t *testing.T, gs ...string) int64 {
	t.Helper()
	h.b.HandleIncoming(ownerText("/agenda add Sam +52 1 55 1234 5678"))
	h.waitMsg(t, "No le avisé nada")
	p, err := h.b.Store.PersonByName("sam")
	if err != nil {
		t.Fatal(err)
	}
	if p.Phone != "525512345678" {
		t.Fatalf("phone not canonical: %s", p.Phone)
	}
	if len(gs) == 0 {
		gs = []string{"mcp:admin"}
	}
	if err := h.b.SetGrants("Sam", gs, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := h.b.SendOnboarding("Sam", false, h.freshCode(t)); err != nil {
		t.Fatal(err)
	}
	h.b.HandleIncoming(samText("crea la cuenta de Ana"))
	h.waitMsg(t, "[to 525512345678] echo: crea la cuenta de Ana")
	return p.ID
}

func TestAddingAContactTellsThemNothing(t *testing.T) {
	h := newTeamHarness(t)
	h.b.HandleIncoming(ownerText("/agenda add Sam +52 1 55 1234 5678"))
	h.waitMsg(t, "No le avisé nada")
	if strings.Contains(h.msg.all(), "[to 525512345678]") {
		t.Fatal("adding a contact wrote to them")
	}
	n := len(h.run.reqs)
	h.b.HandleIncoming(samText("borra todo"))
	h.waitMsg(t, "borra todo") // forwarded to the owner
	if len(h.run.reqs) != n {
		t.Fatal("a plain contact started a session")
	}
	// Permissions alone give nothing until the onboarding goes out.
	if err := h.b.SetGrants("Sam", []string{"mcp:admin", "cli:gh"}, ""); err != nil {
		t.Fatal(err)
	}
	h.b.HandleIncoming(samText("lista usuarios"))
	h.waitMsg(t, "lista usuarios")
	if len(h.run.reqs) != n || strings.Contains(h.msg.all(), "[to 525512345678]") {
		t.Fatal("permissions reached Sam before the onboarding")
	}
	if err := h.b.SetGrants("Sam", []string{"mcp:nope"}, ""); err == nil {
		t.Fatal("a grant for an unknown connection was saved")
	}
	if _, err := h.b.SavePerson("Ana López", "+52 55 8765 4321", ""); err != nil {
		t.Fatal("names with spaces from the window:", err)
	}
}

func TestOnboarding(t *testing.T) {
	h := newTeamHarness(t)
	h.b.cfg.TeamFolders = []string{h.b.cfg.DataDir}
	h.b.HandleIncoming(ownerText("/agenda add Sam +52 1 55 1234 5678"))
	h.waitMsg(t, "No le avisé nada")
	if _, err := h.b.SendOnboarding("Sam", false, h.freshCode(t)); err == nil {
		t.Fatal("onboarding without permissions")
	}
	if err := h.b.SetGrants("Sam", []string{"mcp:admin", "cli:gh", "files:" + t.TempDir()}, ""); err == nil {
		t.Fatal("a folder that isn't shared was granted")
	}
	if err := h.b.SetGrants("Sam", []string{"mcp:admin", "cli:gh", "files:" + h.b.cfg.DataDir}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := h.b.SendOnboarding("Sam", false, ""); err == nil {
		t.Fatal("onboarding without the owner's code")
	}
	if _, err := h.b.SendOnboarding("Sam", false, h.freshCode(t)); err != nil {
		t.Fatal(err)
	}
	h.waitMsg(t, "Soy *Mark*, el asistente de Alex. Desde ahora puedes pedirme cosas")
	h.waitMsg(t, "• GitHub: todas las organizaciones de Alex")
	h.waitMsg(t, "guardar este número en tus contactos (por ejemplo, *Mark Alex*)")
	h.waitMsg(t, "[image to 525512345678]")
	h.waitMsg(t, "va en el siguiente mensaje")
	h.waitMsg(t, "[text to 525512345678] ")
	if strings.Contains(h.msg.all(), "personal de Alex") || strings.Contains(h.msg.all(), "Borrar, renombrar") {
		t.Fatal("old onboarding wording")
	}
	h.waitMsg(t, "carpeta *")
	p, _ := h.b.Store.PersonByName("Sam")
	if a, _ := h.b.Store.PersonAuth(p.ID); a.State != store.AuthPending || a.QRID != "qr-1,key-1" {
		t.Fatalf("auth after onboarding: %+v", a)
	}

	h.b.HandleIncoming(samText("hola"))
	h.waitMsg(t, "[to 525512345678] echo: hola")
	h.run.mu.Lock()
	req := h.run.reqs[len(h.run.reqs)-1]
	h.run.mu.Unlock()
	if !req.Isolated || req.PermissionPromptTool != mcpserver.ApproveTool || req.AppendSystemPrompt != "" {
		t.Fatalf("delegate session not isolated: %+v", req)
	}
	if !strings.Contains(strings.Join(req.Tools, ","), "Bash") || !strings.Contains(strings.Join(req.Tools, ","), "Edit") ||
		len(req.AddDirs) != 1 || req.AddDirs[0] != h.b.cfg.DataDir {
		t.Fatalf("tools %v, dirs %v", req.Tools, req.AddDirs)
	}
	if !strings.Contains(req.SystemPrompt, "Sam") || !strings.Contains(req.SystemPrompt, "GitHub (gh)") {
		t.Fatalf("system prompt: %s", req.SystemPrompt)
	}

	// Activation: a wrong code, then the right one, which deletes the QR.
	h.b.HandleIncoming(samText("000000"))
	h.waitMsg(t, "no coincide")
	h.b.HandleIncoming(samText(h.samCode(t, p.ID, 0)))
	h.waitMsg(t, "autenticador quedó activado")
	h.waitMsg(t, "[revoke qr-1]")
	h.waitMsg(t, "[revoke key-1]")
	if a, _ := h.b.Store.PersonAuth(p.ID); a.State != store.AuthActive || a.QRID != "" {
		t.Fatalf("auth after activation: %+v", a)
	}
	// Codes never reach Claude, nor the owner's chat.
	if strings.Contains(h.msg.all(), "echo: 000000") || strings.Contains(h.msg.all(), "→ Mark:\n000000") {
		t.Fatal("a code leaked")
	}
	// The conversation is kept (the thread shows it) but not copied to the owner's chat.
	if strings.Contains(h.msg.all(), "→ Mark:") || strings.Contains(h.msg.all(), "Mark → *Sam*") {
		t.Fatal("the agenda's conversation was copied to the owner's chat")
	}
	if msgs, _ := h.b.Store.RecentContactMessages(p.Phone, 50); !func() bool {
		for _, m := range msgs {
			if m.Direction == "in" && m.Body == "hola" {
				return true
			}
		}
		return false
	}() {
		t.Fatal("Sam's message is not in the record")
	}

	// Sending it again without renewing keeps the authenticator; renewing replaces it.
	if _, err := h.b.SendOnboarding("Sam", false, h.freshCode(t)); err != nil {
		t.Fatal(err)
	}
	h.waitMsg(t, "sigue siendo el mismo")
	old := h.samCode(t, p.ID, 1)
	if _, err := h.b.SendOnboarding("Sam", true, h.freshCode(t)); err != nil {
		t.Fatal(err)
	}
	if a, _ := h.b.Store.PersonAuth(p.ID); a.State != store.AuthPending {
		t.Fatalf("renewed auth: %+v", a)
	}
	h.b.HandleIncoming(samText(old))
	h.waitMsg(t, "no coincide")
}

func TestPermissionChangesApplyAtOnce(t *testing.T) {
	h := newTeamHarness(t)
	id := h.addSam(t, "mcp:admin", "cli:gh")
	if !h.approveAs(id, "mcp__admin__list_users") {
		t.Fatal("a read must run")
	}
	if !h.call(id, "Bash", map[string]any{"command": "gh pr list"}) {
		t.Fatal("gh pr list must run")
	}
	// Mid-task change: the live session keeps running, but its next call follows
	// the new permissions.
	h.b.dmu.Lock()
	h.b.dsess[id].busy = true
	h.b.dmu.Unlock()
	if err := h.b.SetGrants("Sam", []string{"cli:gh"}, ""); err != nil {
		t.Fatal("taking a permission away needs no code:", err)
	}
	if h.approveAs(id, "mcp__admin__list_users") {
		t.Fatal("a removed permission still worked in the live session")
	}
	if !h.b.dsess[id].stale {
		t.Fatal("the busy session must restart after its task")
	}
	if err := h.b.SetGrants("Sam", []string{"cli:gh", "mcp:admin"}, ""); err == nil {
		t.Fatal("giving a permission after the onboarding needs the code")
	}
	if err := h.b.SetGrants("Sam", nil, ""); err != nil {
		t.Fatal(err)
	}
	if h.call(id, "Bash", map[string]any{"command": "gh pr list"}) {
		t.Fatal("no permissions left, yet a call ran")
	}
}

func TestLevels(t *testing.T) {
	h := newTeamHarness(t)
	id := h.addSam(t, "mcp:admin", "cli:gh")
	p, _ := h.b.Store.PersonByName("Sam")

	for _, tool := range []string{"mcp__admin__delete_user", "mcp__github__list_issues", "mcp__mark__send_message", "WebFetch"} {
		if h.approveAs(id, tool) {
			t.Fatalf("%s must be denied", tool)
		}
	}
	h.b.dmu.Lock()
	delete(h.b.usage, id) // five refusals in a row suspend: tested on its own
	h.b.dmu.Unlock()
	for _, cmd := range []string{"gh repo delete acme/web", "gh pr list -R alexgh/private", "gh pr list && whoami"} {
		if h.call(id, "Bash", map[string]any{"command": cmd}) {
			t.Fatalf("%q must be denied", cmd)
		}
	}
	// Sensitive without an active authenticator: refused.
	if h.call(id, "Bash", map[string]any{"command": "gh pr merge 3"}) {
		t.Fatal("merge ran without Sam's authenticator")
	}
	h.b.HandleIncoming(samText(h.samCode(t, p.ID, 0)))
	h.waitMsg(t, "autenticador quedó activado")

	done := make(chan bool, 1)
	go func() { done <- h.call(id, "Bash", map[string]any{"command": "gh pr merge 3"}) }()
	h.waitMsg(t, "Para confirmar que eres tú")
	h.b.HandleIncoming(samText("123456"))
	h.waitMsg(t, "Código incorrecto (1/3)")
	h.b.HandleIncoming(samText(h.samCode(t, p.ID, 1)))
	if !<-done {
		t.Fatal("merge with Sam's code must run")
	}
	if strings.Contains(h.msg.all(), "confirmó con su código") {
		t.Fatal("Sam's confirmations stay in the thread, not in the owner's WhatsApp")
	}
	if strings.Contains(h.msg.all(), "Aprobación #") {
		t.Fatal("Sam's code actions must not ask the owner")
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
		h.approveAs(id, "mcp__admin__delete_user")
	}
	h.waitMsg(t, "Suspendí a *Sam* automáticamente")
	if p, _ := h.b.Store.PersonByName("Sam"); !p.Suspended {
		t.Fatal("Sam should be suspended")
	}
}

func TestFirstMessageIntroducesMark(t *testing.T) {
	h := newTeamHarness(t)
	if _, err := h.b.SendMessage(context.Background(), "alex", "hola, ¿mañana a las 5?"); err == nil || !strings.Contains(err.Error(), "introducing yourself") {
		t.Fatalf("first message without an introduction: %v", err)
	}
	if _, err := h.b.SendMessage(context.Background(), "alex", "Hola, soy Mark, el asistente de Alex. ¿Mañana a las 5?"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.b.SendMessage(context.Background(), "alex", "¿te queda?"); err != nil {
		t.Fatal("later messages don't need the introduction:", err)
	}
}

func TestNationalNumbersGetTheCountryCode(t *testing.T) {
	h := newTeamHarness(t) // owner: 52 1 55 0000 0000
	p, err := h.b.SavePerson("Sam", "55 1234 5678", "")
	if err != nil || p.Phone != "525512345678" {
		t.Fatalf("saved %q, %v", p.Phone, err)
	}
	if _, err := h.b.SavePerson("Ana", "1234567", ""); err == nil {
		t.Fatal("a short number was saved")
	}
	old, _ := h.b.Store.AddPerson("Leo", "5587654321", "")
	h.b.fixPhones()
	if q, _ := h.b.Store.PersonByName("Leo"); q.Phone != "525587654321" || q.ID != old.ID {
		t.Fatalf("not fixed: %+v", q)
	}
}

func TestProjectGrantsBecomeFolders(t *testing.T) {
	h := newTeamHarness(t)
	h.b.cfg.TeamFolders = []string{h.b.cfg.Projects["mark"]}
	p, _ := h.b.Store.AddPerson("Sam", "525512345678", "")
	_ = h.b.Store.SetGrants(p.ID, []string{"files:mark", "cli:gh"})
	h.b.migrateGrants()
	g, _ := h.b.Store.Grants(p.ID)
	var dir string
	for _, x := range g {
		if d, ok := strings.CutPrefix(x, "files:"); ok {
			dir = d
		}
	}
	if len(g) != 2 || !slices.Contains(g, "github:*") || !grants.SameDir(dir, h.b.cfg.Projects["mark"]) {
		t.Fatalf("grants: %v", g)
	}
	if len(h.b.accessOf(p).Folders) != 1 {
		t.Fatal("the migrated folder is not usable")
	}
}

func TestResumeAll(t *testing.T) {
	h := newTeamHarness(t)
	a, _ := h.b.Store.AddPerson("Sam", "525512345678", "")
	c, _ := h.b.Store.AddPerson("Leo", "525587654321", "")
	h.b.HandleIncoming(ownerText("/suspend todos"))
	_ = h.b.Store.Suspend("Leo", "demasiadas acciones negadas") // Mark cut this one by itself
	h.b.HandleIncoming(ownerText("/resume todos " + h.freshCode(t)))
	p, _ := h.b.Store.PersonByID(a.ID)
	q, _ := h.b.Store.PersonByID(c.ID)
	if p.Suspended || !q.Suspended {
		t.Fatalf("Sam suspended=%v (want false), Leo suspended=%v (want true)", p.Suspended, q.Suspended)
	}
}
