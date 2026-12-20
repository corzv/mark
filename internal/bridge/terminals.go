package bridge

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
)

// TermView describes a terminal of Mark's window for WhatsApp.
type TermView struct {
	ID    string
	Title string
	Kind  string // shell | claude
	Cwd   string
	State string // prompt | running | exited | ""
}

// Terminals lets WhatsApp follow a terminal open in Mark's window: what the owner
// writes goes into it, and what it answers comes back. Implemented by termlink.
type Terminals interface {
	List() []TermView
	// Attach starts following a terminal; its replies reach the owner on WhatsApp.
	Attach(id string) (TermView, error)
	// Detach stops following; ok is false when nothing was followed.
	Detach() (TermView, bool)
	Attached() (TermView, bool)
	// Submit types text into the followed terminal and presses Enter.
	Submit(text string) error
	// Keys presses keys in the followed terminal: "1", "enter", "esc", "up"…
	Keys(spec string) error
	// Screen is the text a terminal shows now ("" = the followed one).
	Screen(id string) (string, error)
	// Interrupt stops what the followed terminal is doing (Esc for Claude, Ctrl+C for a shell).
	Interrupt()
}

type termHolder struct {
	mu sync.Mutex
	t  Terminals
}

// SetTerminals connects the window's terminals (nil: none).
func (b *Bridge) SetTerminals(t Terminals) {
	b.terms.mu.Lock()
	b.terms.t = t
	b.terms.mu.Unlock()
}

func (b *Bridge) terminals() Terminals {
	b.terms.mu.Lock()
	defer b.terms.mu.Unlock()
	return b.terms.t
}

// Say sends the owner a message on WhatsApp, formatted and split like Claude's replies.
func (b *Bridge) Say(text string) { b.reply(text) }

// ReadsOutside reports whether a tool brings in content from outside (web, mail,
// trackers): after one, approvals warn about prompt injection.
func ReadsOutside(tool string) bool { return externalContentRe.MatchString(tool) }

// Verdict is how a tool call of a terminal's Claude Code was judged.
type Verdict int

const (
	VerdictAllowed  Verdict = iota // the policy lets it run without asking
	VerdictApproved                // the owner said yes (or their recent code covers it)
	VerdictDenied                  // the policy, the guard or the owner said no
)

// ApproveTerminal judges a tool call of Claude Code in a terminal that WhatsApp
// follows, with the same policy, guard and codes as Mark's own sessions, asking
// the owner on WhatsApp when the policy says so. cwd is the terminal's folder;
// msg explains a denial to Claude.
func (b *Bridge) ApproveTerminal(ctx context.Context, tool string, input map[string]any, cwd string, tainted bool) (Verdict, string) {
	ok, _, msg, asked := b.approve(ctx, tool, input, cwd, tainted, originWhatsApp)
	switch {
	case !ok:
		return VerdictDenied, msg
	case asked:
		return VerdictApproved, ""
	}
	return VerdictAllowed, ""
}

// followedTerminal is the terminal WhatsApp follows now, if any.
func (b *Bridge) followedTerminal() (Terminals, TermView, bool) {
	t := b.terminals()
	if t == nil {
		return nil, TermView{}, false
	}
	v, ok := t.Attached()
	return t, v, ok
}

// toTerminal sends the owner's message to the followed terminal; false when
// WhatsApp follows none.
func (b *Bridge) toTerminal(text string) bool {
	t, v, ok := b.followedTerminal()
	if !ok {
		return false
	}
	if err := t.Submit(text); err != nil {
		b.reply("⚠️ No pude escribir en la terminal " + v.ID + ": " + err.Error())
	}
	return true
}

func describeTerm(v TermView) string {
	kind := "🖥️"
	if v.Kind == "claude" {
		kind = "✻"
	}
	state := map[string]string{"running": "trabajando", "prompt": "esperando", "exited": "terminada"}[v.State]
	if state != "" {
		state = " · " + state
	}
	return fmt.Sprintf("*%s* %s %s · %s%s", v.ID, kind, v.Title, shortPath(v.Cwd), state)
}

func shortPath(p string) string {
	parts := strings.Split(filepath.ToSlash(p), "/")
	if len(parts) > 3 {
		parts = parts[len(parts)-3:]
	}
	return strings.Join(parts, "/")
}

// FollowTerminal is the window's "follow on WhatsApp" switch: like /term N, or
// /term off when id is "".
func (b *Bridge) FollowTerminal(id string) {
	if id == "" {
		b.termCommand(b.reply, []string{"off"})
		return
	}
	b.termCommand(b.reply, []string{id})
}

// termCommand is /term: list the window's terminals, follow one, or let go.
func (b *Bridge) termCommand(say func(string), args []string) {
	t := b.terminals()
	if t == nil {
		say("Las terminales no están disponibles.")
		return
	}
	if len(args) == 0 {
		list := t.List()
		if len(list) == 0 {
			say("No hay terminales abiertas en la ventana de Mark.")
			return
		}
		var sb strings.Builder
		sb.WriteString("📟 *Terminales abiertas*\n")
		cur, attached := t.Attached()
		for _, v := range list {
			sb.WriteString(describeTerm(v))
			if attached && v.ID == cur.ID {
				sb.WriteString(" ← la sigues")
			}
			sb.WriteString("\n")
		}
		sb.WriteString("\n/term N para seguir una desde aquí · /term off para soltarla")
		say(sb.String())
		return
	}
	switch a := strings.ToLower(args[0]); a {
	case "off", "salir", "soltar", "stop":
		if v, ok := t.Detach(); ok {
			say("🖥️ Solté la terminal " + v.ID + ". Lo que escribas vuelve a Mark.")
		} else {
			say("No estabas siguiendo ninguna terminal.")
		}
	default:
		v, err := t.Attach(strings.TrimPrefix(a, "#"))
		if err != nil {
			say("⚠️ " + err.Error())
			return
		}
		msg := "📟 Sigo la terminal " + describeTerm(v) + ".\nLo que escribas aquí le llega"
		if v.Kind == "claude" {
			msg += " a Claude, y te paso lo que responda y lo que pida aprobar."
		} else {
			msg += " a la shell, y te paso la salida de cada comando."
		}
		msg += "\n/k TECLAS para menús (/k 1, /k esc) · /pantalla para ver la terminal · /term off para soltarla"
		say(msg)
	}
}

// keysCommand is /k: press keys in the followed terminal.
func (b *Bridge) keysCommand(say func(string), args []string) {
	t, _, ok := b.followedTerminal()
	if !ok {
		say("No sigues ninguna terminal. /term para ver cuáles hay.")
		return
	}
	if len(args) == 0 {
		say("Ejemplos: /k 1 · /k enter · /k esc · /k up up enter · /k ctrl+c")
		return
	}
	if err := t.Keys(strings.Join(args, " ")); err != nil {
		say("⚠️ " + err.Error())
	}
}

// screenCommand is /pantalla: what the followed terminal shows.
func (b *Bridge) screenCommand(say func(string), args []string) {
	t := b.terminals()
	if t == nil {
		say("Las terminales no están disponibles.")
		return
	}
	id := "" // the followed one; /pantalla N looks at another without following it
	if len(args) == 1 {
		id = strings.TrimPrefix(args[0], "#")
	} else if _, ok := t.Attached(); !ok {
		say("No sigues ninguna terminal. /pantalla N muestra la N; /term lista las abiertas.")
		return
	}
	scr, err := t.Screen(id)
	if err != nil {
		say("⚠️ " + err.Error())
		return
	}
	say(screenMessage(scr))
}

// screenMessage fits a terminal screen in a WhatsApp message.
func screenMessage(scr string) string {
	lines := strings.Split(strings.TrimRight(scr, "\n"), "\n")
	var keep []string
	for _, l := range lines {
		if strings.TrimSpace(l) != "" || (len(keep) > 0 && keep[len(keep)-1] != "") {
			keep = append(keep, strings.TrimRight(l, " "))
		}
	}
	if len(keep) > 40 {
		keep = keep[len(keep)-40:]
	}
	out := strings.Join(keep, "\n")
	if r := []rune(out); len(r) > 3500 {
		out = "…" + string(r[len(r)-3500:])
	}
	if strings.TrimSpace(out) == "" {
		return "(la terminal está en blanco)"
	}
	return "```\n" + out + "\n```"
}
