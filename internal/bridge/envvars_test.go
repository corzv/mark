package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"mark/internal/projects"
)

type fakeIndex map[string][]string // Vercel project → teams

func (f fakeIndex) Find(string, projects.Filter) string { return "" }
func (f fakeIndex) VercelTeams(p string) []string       { return f[p] }

func TestParsePaste(t *testing.T) {
	vars, hint, err := parsePaste("/env shop prod\n# Database\nexport API_KEY=\"a b=c\"\n\nTOKEN='x' \nPLAIN=value # trailing comment\nnot a variable line\nKEY=\"-----BEGIN\nLINE2\n-----END\"\nAPI_KEY=final")
	if err != nil {
		t.Fatal(err)
	}
	if hint != "shop prod" || envNames(vars) != "API_KEY, TOKEN, PLAIN, KEY" {
		t.Fatalf("hint %q, vars %v", hint, envNames(vars))
	}
	want := map[string]string{"API_KEY": "final", "TOKEN": "x", "PLAIN": "value", "KEY": "-----BEGIN\nLINE2\n-----END"}
	for _, v := range vars {
		if want[v.key] != v.value {
			t.Errorf("%s = %q, want %q", v.key, v.value, want[v.key])
		}
	}
	if _, _, err := parsePaste("/env shop"); err == nil {
		t.Error("no variables must fail")
	}
	if ts, err := normTargets([]string{"prod, preview"}); err != nil || strings.Join(ts, ",") != "production,preview" {
		t.Errorf("targets %v %v", ts, err)
	}
}

func TestEnvNeverReachesClaudeNorLogs(t *testing.T) {
	h := newTeamHarness(t)
	id := h.addSam(t, "vercel:acme")
	p, _ := h.b.Store.PersonByID(id)
	h.b.Projects = fakeIndex{"shop": {"acme"}, "blog": {"other"}}
	var mu sync.Mutex
	var calls []string
	old := envAPI
	envAPI = func(_ context.Context, team, project string, body []byte) ([]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		var b map[string]any
		_ = json.Unmarshal(body, &b)
		calls = append(calls, fmt.Sprintf("%s/%s %v %v %v %v", team, project, b["key"], b["value"], b["type"], b["target"]))
		return []byte(`{"created":{}}`), nil
	}
	defer func() { envAPI = old }()
	h.b.HandleIncoming(samText(h.samCode(t, id, 0)))
	h.waitMsg(t, "autenticador quedó activado")

	// The .env comes first, without saying where: the session gets the names only.
	const secret = "s3cret-value-123"
	h.b.HandleIncoming(samText("/env\n# keys\nAPI_KEY=" + secret + "\nOTHER=\"x y\""))
	h.waitMsg(t, "pasted environment variables with /env: API_KEY, OTHER")
	set := h.b.personSetEnv(id)

	// A team they don't have: refused, the values stay held.
	if out := set(context.Background(), "blog", []string{"production"}); !strings.Contains(out, "no está entre sus permisos") {
		t.Fatalf("blog: %s", out)
	}
	res := make(chan string, 1)
	go func() { res <- set(context.Background(), "shop", []string{"production"}) }()
	h.waitMsg(t, "Para confirmar que eres tú")
	h.b.HandleIncoming(samText(h.samCode(t, p.ID, 1)))
	if out := <-res; !strings.Contains(out, "Guardé API_KEY, OTHER en *shop* (production)") {
		t.Fatalf("set_env: %s", out)
	}
	mu.Lock()
	got := strings.Join(calls, "\n")
	mu.Unlock()
	if !strings.Contains(got, "acme/shop API_KEY "+secret+" sensitive [production]") || !strings.Contains(got, "acme/shop OTHER x y sensitive") {
		t.Fatalf("vercel calls:\n%s", got)
	}
	// Used up: a second call has nothing to apply.
	if out := set(context.Background(), "shop", []string{"production"}); !strings.Contains(out, "No pasted variables") {
		t.Fatalf("second set_env: %s", out)
	}
	// The value is nowhere: chats, mirrors, the log, Claude's sessions.
	if strings.Contains(h.msg.all(), secret) {
		t.Fatal("the value reached a chat or a session")
	}
	h.run.mu.Lock()
	for _, r := range h.run.reqs {
		if strings.Contains(fmt.Sprintf("%+v", r), secret) {
			t.Fatal("the value reached Claude")
		}
	}
	h.run.mu.Unlock()
	msgs, _ := h.b.Store.RecentContactMessages(p.Phone, 50)
	for _, m := range msgs {
		if strings.Contains(m.Body, secret) {
			t.Fatal("the value was logged")
		}
	}
	// The owner sees which names were pasted, in the record (the thread), not their chat.
	named := false
	for _, m := range msgs {
		named = named || strings.Contains(m.Body, "/env [API_KEY, OTHER: valores ocultos]")
	}
	if !named {
		t.Fatal("the owner must see which names were pasted")
	}
}

func TestEnvNamesNeverShowValues(t *testing.T) {
	h := newTeamHarness(t)
	id := h.addSam(t, "vercel:acme")
	h.b.Projects = fakeIndex{"shop": {"acme"}, "blog": {"other"}}
	old := envListAPI
	envListAPI = func(_ context.Context, team, project string) ([]byte, error) {
		return []byte(`{"envs":[{"key":"PUBLIC_URL","value":"https://plain.example","type":"plain","target":["production","preview"],"updatedAt":1797450000000,"lastEditedByDisplayName":"Alex"},
			{"key":"API_KEY","value":"eyJlbmNyeXB0ZWQ","type":"sensitive","target":["production"]}]}`), nil
	}
	defer func() { envListAPI = old }()
	out := h.b.personEnvNames(id)("shop")
	if strings.Contains(out, "plain.example") || strings.Contains(out, "eyJ") {
		t.Fatalf("a value leaked:\n%s", out)
	}
	if !strings.Contains(out, "API_KEY · production · secreta") || !strings.Contains(out, "PUBLIC_URL · production, preview · texto") || !strings.Contains(out, "por Alex") {
		t.Fatalf("list:\n%s", out)
	}
	if out := h.b.personEnvNames(id)("blog"); !strings.Contains(out, "no está entre sus permisos") {
		t.Fatalf("another team: %s", out)
	}
}

func TestLooksLikeEnv(t *testing.T) {
	yes := []string{"API_KEY=sk_live_abcdef", "A=1\nB=2", "SMS_SID=AC0123456789\n\npuedes agregarlas a shop?", "export DATABASE_URL=\"postgres://u:p@h/db\""}
	no := []string{"hola", "usa x=5 en la fórmula", "if a == b", "/project dev", "KEY=val"}
	for _, s := range yes {
		if !looksLikeEnv(s) {
			t.Errorf("%q should look like a .env", s)
		}
	}
	for _, s := range no {
		if looksLikeEnv(s) {
			t.Errorf("%q should not", s)
		}
	}
	paste, prose := splitEnv("API_KEY=secret-1\n# db\nTOKEN=\"multi\nline\"\n\npuedes agregarlas al admin y hacer redeploy?")
	vars, _, err := parsePaste(paste)
	if err != nil || envNames(vars) != "API_KEY, TOKEN" || vars[1].value != "multi\nline" {
		t.Fatalf("vars %v %v", vars, err)
	}
	if prose != "puedes agregarlas al admin y hacer redeploy?" || strings.Contains(prose, "secret-1") {
		t.Fatalf("prose %q", prose)
	}
}

func TestPastedEnvWithoutCommand(t *testing.T) {
	h := newTeamHarness(t)
	id := h.addSam(t, "vercel:acme")
	p, _ := h.b.Store.PersonByID(id)
	const secret = "AC0123456789abcdef"
	h.b.HandleIncoming(samText("SMS_SID=" + secret + "\nSMS_TOKEN=tok-987654\n\nagrégalas al admin"))
	h.waitMsg(t, "pasted environment variables with /env: SMS_SID, SMS_TOKEN")
	h.waitMsg(t, "agrégalas al admin")
	if strings.Contains(h.msg.all(), secret) {
		t.Fatal("a pasted value reached a chat or the session")
	}
	msgs, _ := h.b.Store.RecentContactMessages(p.Phone, 10)
	for _, m := range msgs {
		if strings.Contains(m.Body, secret) {
			t.Fatal("a pasted value was logged")
		}
	}
}

func TestCodeGrace(t *testing.T) {
	h := newTeamHarness(t)
	id := h.addSam(t, "github:acme")
	p, _ := h.b.Store.PersonByID(id)
	h.b.HandleIncoming(samText(h.samCode(t, id, 0)))
	h.waitMsg(t, "autenticador quedó activado")
	done := make(chan bool, 1)
	go func() { done <- h.call(id, "Bash", map[string]any{"command": "gh pr merge 3 -R acme/web"}) }()
	h.waitMsg(t, "Para confirmar que eres tú")
	h.b.HandleIncoming(samText(h.samCode(t, p.ID, 1)))
	if !<-done {
		t.Fatal("merge with the code")
	}
	before := strings.Count(h.msg.all(), "Para confirmar que eres tú")
	// Right after: no new code.
	if ok, _, why := h.delegatesOf().fn(id)(context.Background(), "Bash", map[string]any{"command": "gh pr merge 4 -R acme/web"}); !ok {
		t.Fatalf("within the grace window it must run: %s", why)
	}
	if strings.Count(h.msg.all(), "Para confirmar que eres tú") != before {
		t.Fatal("it asked again within the grace window")
	}
	// Suspended and back: the grace is gone.
	h.b.HandleIncoming(ownerText("/suspend Sam"))
	h.b.HandleIncoming(ownerText("/resume Sam " + h.freshCode(t)))
	h.waitMsg(t, "reactivado")
	if h.b.recentCode(id) {
		t.Fatal("a suspension must end the grace window")
	}
}
