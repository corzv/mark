package ui

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"mark/internal/bridge"
	"mark/internal/policy"
)

func TestEnglish(t *testing.T) {
	for es, want := range map[string]string{
		"":                     "",
		"something unknown":    "something unknown",
		"```\nactivo · x\n```": "```\nactivo · x\n```",
		"activo, QR vencido":   "active, QR expired",
		"✅ proyecto: *mark* (retomo la sesión anterior)": "✅ Project: *mark* (picking up the last session)",
		"⚠️ no existe la conexión \"x\"":                 "⚠️ there is no connection \"x\"",
		"🟢 *Sam* · +5215511111111 · Carpeta web (leer y editar), GitHub: acme · activo, autenticador sin activar":                                                                                "🟢 *Sam*, +5215511111111, Folder web (read and edit), GitHub: acme, active, authenticator not activated",
		"🟢 Activo\nClaude: sin proceso\nUso: 5h 20% · 7d 30%\nEncendido hace 5s":                                                                                                                 "🟢 Active\nClaude: not running\nUse: 5h 20%, 7d 30%\nUp for 5s",
		"*api* · ✂️ cortada · 5 herramientas, 3 con anotaciones\nlectura (2): a, b":                                                                                                              "*api*, ✂️ cut, 5 tools, 3 annotated\nread (2): a, b",
		"✂️ Corté *x* para todos. Detuve 2 sesiones del equipo y tu tarea en curso.\nOjo: esto apaga la conexión en Mark. Si sospechas que el token se filtró, revócalo también en el servicio.": "✂️ Cut *x* for everyone. Team sessions stopped: 2, and your running task.\nNote: this turns the connection off in Mark. If you think the token leaked, revoke it in the service too.",
		"*1* 🖥️ pwsh · dev/mark · trabajando ← la sigues":                                                                                                                                        "*1* 🖥️ pwsh, dev/mark, working (followed)",
		"No existe la cuenta \"x\". Opciones: a, b":                                                                                                                                              "There is no account \"x\". Options: a, b",
		"Ya estás en la proyecto *web*.":                  "You are already in the project *web*.",
		"Agenda: 3 personas (2 activas) · en sesión: Sam": "Agenda: 3 people (2 active), in session: Sam",
		"🟢 Reactivé a 2 con sus mismos permisos. 1 siguen suspendidos porque Mark los cortó solo: reactívalos uno por uno.": "🟢 People reactivated with the same permissions: 2. Still suspended because Mark cut them off by itself: 1. Reactivate those one by one.",
		"⚠️ %s raro": "⚠️ %s raro",
	} {
		if got := english(es); got != want {
			t.Errorf("english(%q)\n got %q\nwant %q", es, got, want)
		}
	}
	s := snapshotEN(bridge.Snapshot{Pending: []bridge.PendingView{{Reason: "envía un correo", Detail: "Mensaje para *Sam*:\n«hola»", Question: "¿Sigo?"}}})
	if p := s.Pending[0]; p.Reason != "sends an email" || p.Detail != "Message to *Sam*:\n«hola»" || p.Question != "¿Sigo?" {
		t.Errorf("pending: %+v", p)
	}
}

// pieces are messages the bridge builds in parts; TestEnglish covers them whole.
var pieces = []string{"No existe la x7", "Ya estás en la x7", "· en sesión: x7", "x7 siguen suspendidos", "✂️ Corté *x7*", "← la sigues"}

var spanish = regexp.MustCompile(`(?i)[áéíóúñ¿¡·]|\b(uso|para|con|sin|una?|tu|las?|los|del|activo|suspendido|falta|ninguna)\b`)

// Every reply of the owner's commands has its English: a message changed or
// added in the bridge fails here until messages has it too.
func TestEveryCommandReplyHasEnglish(t *testing.T) {
	for _, r := range policy.Builtins {
		if _, ok := phrase(r.Reason); !ok && r.Reason != "deploy" {
			t.Errorf("no English for the reason %q", r.Reason)
		}
	}
	verb := regexp.MustCompile(`%[a-z]`)
	seen := 0
	for _, name := range []string{"commands.go", "agenda.go", "terminals.go"} {
		f, err := parser.ParseFile(token.NewFileSet(), filepath.Join("..", "bridge", name), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		var text func(e ast.Expr) string
		text = func(e ast.Expr) string {
			switch x := e.(type) {
			case *ast.BasicLit:
				s, _ := strconv.Unquote(x.Value)
				return s
			case *ast.BinaryExpr:
				return text(x.X) + text(x.Y)
			}
			return "x7"
		}
		ast.Inspect(f, func(n ast.Node) bool {
			c, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			fn, arg := "", 0
			switch x := c.Fun.(type) {
			case *ast.Ident:
				fn = x.Name
			case *ast.SelectorExpr:
				fn = x.Sel.Name
			}
			switch fn {
			case "Alert", "Send": // alerts go to the phone
				return false
			case "say", "New", "Errorf", "Sprintf", "WriteString":
			case "Fprintf":
				arg = 1
			default:
				return true
			}
			if len(c.Args) <= arg {
				return true
			}
			s := strings.TrimSpace(verb.ReplaceAllString(text(c.Args[arg]), "x7"))
			if !spanish.MatchString(s) {
				return true
			}
			seen++
			for _, p := range pieces {
				if strings.HasPrefix(s, p) {
					return true
				}
			}
			if got := english(s); spanish.MatchString(got) {
				t.Errorf("%s: no English for %q (got %q)", name, s, got)
			}
			return true
		})
	}
	if seen < 60 {
		t.Errorf("only %d messages checked: did the bridge move?", seen)
	}
}
