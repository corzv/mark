package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"mark/internal/claude"
	"mark/internal/gitguard"
	"mark/internal/guard"
	"mark/internal/mcpserver"
	"mark/internal/pending"
	"mark/internal/policy"
	"mark/internal/selfupdate"
)

const maxBadCodes = 3

// ownerCode keys the owner's code grace next to the agenda's, whose ids start at 1.
const ownerCode int64 = 0

// Approve implements mcpserver.Host: Claude Code calls it before running a tool.
func (b *Bridge) Approve(ctx context.Context, tool string, input map[string]any) (bool, map[string]any, string) {
	b.mu.Lock()
	tainted := b.tainted
	projectDir, _ := b.cfg.ProjectDir(b.project)
	b.mu.Unlock()
	ok, out, msg, _ := b.approve(ctx, tool, input, projectDir, tainted, b.currentOrigin())
	return ok, out, msg
}

// approve judges a tool call with the policy and the guard, and asks the owner
// where origin replies (the bar or WhatsApp) when the policy says so. asked
// reports whether the owner (or their recent code) decided, not the policy alone.
func (b *Bridge) approve(ctx context.Context, tool string, input map[string]any, projectDir string, tainted bool, origin string) (ok bool, out map[string]any, msg string, asked bool) {
	b.mu.Lock()
	paused := b.paused
	b.mu.Unlock()
	if paused {
		return false, nil, "Mark is stopped (/kill). Do nothing else.", false
	}
	notify := func(kind, text string) { b.out(origin, kind, text) }

	// Commit hygiene is enforced here, not by Claude Code settings.
	if tool == "Bash" || tool == "PowerShell" {
		if cmd, ok := input["command"].(string); ok {
			if scrubbed, changed := gitguard.ScrubCommand(cmd); changed {
				input["command"] = scrubbed
				b.Log.Info("scrubbed AI attribution from command")
			}
		}
	}

	dec := b.Policy.Evaluate(tool, input, projectDir)
	if b.Guard != nil {
		switch g := b.Guard.Check(tool, input, projectDir); g.Verdict {
		case guard.Block:
			dec = policy.Decision{Level: policy.Deny, Reason: g.Reason}
		case guard.Ask:
			if dec.Level == policy.Allow {
				dec = policy.Decision{Level: policy.Ask, Reason: g.Reason}
			}
		}
	}
	if tool == mcpserver.SetConfigTool && dec.Level != policy.Deny {
		if setting, _ := input["setting"].(string); selfupdate.Sensitive(setting) {
			dec = policy.Decision{Level: policy.TOTP, Reason: "decide a quién obedezco o qué puedo hacer"}
		}
	}
	b.Log.Info("approval", "tool", tool, "level", dec.Level, "reason", dec.Reason)
	switch dec.Level {
	case policy.Allow:
		return true, input, "", false
	case policy.Deny:
		notify("error", fmt.Sprintf("⛔ Bloqueé %s (%s).", b.selfDetail(tool, input), dec.Reason))
		return false, nil, "Blocked by the owner's policy: " + dec.Reason + ". Do not retry it another way.", false
	}
	needTOTP := dec.Level == policy.TOTP
	if needTOTP && b.verifier() == nil {
		notify("error", "🔐 Bloqueé una acción crítica ("+dec.Reason+") porque no hay app autenticadora configurada. En la PC ejecuta `mark totp-setup`.")
		return false, nil, "Blocked: this action needs the owner's authenticator code, which is not set up yet. Tell the owner and stop.", false
	}

	// Right after the owner confirmed with their code, the next critical steps of
	// the same work don't ask again. Not when the session read outside content:
	// that content could be what asks for the next step.
	if needTOTP && !tainted && b.recentCode(ownerCode) {
		detail := b.selfDetail(tool, input)
		notify("note", "🔓 "+detail+" ("+dec.Reason+"): aprobada con tu código de hace unos minutos.")
		b.Alerts.Send("Acción crítica aprobada", detail, true)
		return true, input, "", true
	}

	item := b.pending.Add(&pending.Item{
		Kind: pending.Approval, NeedTOTP: needTOTP, Tool: tool,
		Detail: b.selfDetail(tool, input), Reason: dec.Reason,
	})
	var sb strings.Builder
	fmt.Fprintf(&sb, "🔐 *Aprobación #%d* · %s\n%s", item.ID, dec.Reason, item.Detail)
	if tainted {
		sb.WriteString("\n⚠️ En esta sesión Claude leyó contenido externo (web, correo, issues). Confirma que esto lo pediste tú.")
	}
	if needTOTP {
		sb.WriteString("\nResponde con el código de tu app autenticadora, o *no*.")
	} else {
		sb.WriteString("\nResponde *si* o *no*.")
	}
	if b.local(origin) {
		_ = b.Store.LogMessage("out", "[PC] "+sb.String())
		var opts []string
		if !needTOTP {
			opts = []string{"si", "no"}
		}
		b.Desk.Post("ask", sb.String(), opts)
	} else {
		b.reply(sb.String())
	}
	if origin == originDesktop && b.Speech != nil {
		if b.local(origin) {
			b.Speech.Say("Necesito tu aprobación; está en la barra.")
		} else {
			b.Speech.Say("Necesito tu aprobación; te la mandé por WhatsApp.")
		}
	}

	defer b.holdTyping()()
	timer := time.NewTimer(b.cfg.Permissions.Timeout)
	defer timer.Stop()
	select {
	case r := <-item.Wait():
		if r.Approved {
			if needTOTP {
				b.Alerts.Send("Acción crítica aprobada", item.Detail, true)
			}
			return true, input, "", true
		}
		msg := "The owner denied this action."
		if r.Reason != "" {
			msg += " (" + r.Reason + ")"
		}
		return false, nil, msg + " Do not retry it another way; ask if unsure.", true
	case <-ctx.Done():
		b.pending.Remove(item.ID)
		return false, nil, "Approval cancelled.", false
	case <-timer.C:
		b.pending.Remove(item.ID)
		notify("note", fmt.Sprintf("⌛ La aprobación #%d expiró y la rechacé.", item.ID))
		return false, nil, "The owner did not answer in time; the action was denied.", false
	}
}

// Ask implements mcpserver.Host: shows Claude's question and waits for the answer.
func (b *Bridge) Ask(ctx context.Context, question string, options []string) (string, error) {
	item := b.pending.Add(&pending.Item{Kind: pending.Question, Question: question, Options: options})
	var sb strings.Builder
	sb.WriteString("❓ " + strings.TrimSpace(question))
	for i, o := range options {
		fmt.Fprintf(&sb, "\n%d. %s", i+1, o)
	}
	if len(options) > 0 {
		sb.WriteString("\nResponde con el número o con tu respuesta.")
	}
	origin := b.currentOrigin()
	if origin == originDesktop && b.Speech != nil {
		spoken := question
		if len(options) > 0 {
			spoken += " Opciones: " + strings.Join(options, ", ") + "."
		}
		b.Speech.Say(spoken)
	}
	if b.local(origin) {
		_ = b.Store.LogMessage("out", "[PC] "+sb.String())
		b.Desk.Post("ask", strings.TrimSpace(question), options)
	} else if n := len(options); n >= 2 && n <= 12 {
		if pollID, err := b.Messenger.SendPoll(b.root, claude.Truncate(question, 250), options); err == nil {
			b.pending.SetPoll(item.ID, pollID)
			b.reply("(Vota en la encuesta, o responde con el número o con tu respuesta.)")
		} else {
			b.Log.Warn("send poll failed, falling back to text", "err", err)
			b.reply(sb.String())
		}
	} else {
		b.reply(sb.String())
	}

	defer b.holdTyping()()
	timer := time.NewTimer(b.cfg.Permissions.Timeout)
	defer timer.Stop()
	select {
	case r := <-item.Wait():
		if r.Answer == "" {
			return "", errors.New("the question was cancelled: " + r.Reason)
		}
		return r.Answer, nil
	case <-ctx.Done():
		b.pending.Remove(item.ID)
		return "", ctx.Err()
	case <-timer.C:
		b.pending.Remove(item.ID)
		return "", errors.New("the user did not answer in time")
	}
}

// tryResolve treats text as an answer to an open approval or question.
func (b *Bridge) tryResolve(text string) bool {
	approvals := b.pending.List(pending.Approval)
	questions := b.pending.List(pending.Question)
	if len(approvals) == 0 && len(questions) == 0 {
		return false
	}
	word, id := parseReply(text)

	if len(approvals) > 0 {
		pick := func(prefer func(*pending.Item) bool) *pending.Item {
			if id > 0 {
				for _, a := range approvals {
					if a.ID == id {
						return a
					}
				}
			}
			for _, a := range approvals {
				if prefer(a) {
					return a
				}
			}
			return approvals[0]
		}
		switch {
		case isCode(word):
			it := pick(func(i *pending.Item) bool { return i.NeedTOTP })
			if b.verifier() == nil {
				b.notify("error", "No hay app autenticadora configurada.")
				return true
			}
			if !b.verifier().Verify(word) {
				b.badCode()
				return true
			}
			b.resetBadCodes()
			b.setCodeOK(ownerCode, true)
			b.pending.Resolve(it.ID, pending.Response{Approved: true})
			b.notify("note", fmt.Sprintf("✅ #%d aprobada.", it.ID))
			return true
		case isYes(word):
			it := pick(func(i *pending.Item) bool { return !i.NeedTOTP })
			if it.NeedTOTP {
				b.notify("note", fmt.Sprintf("La #%d es crítica: necesito el código de tu app autenticadora.", it.ID))
				return true
			}
			b.pending.Resolve(it.ID, pending.Response{Approved: true})
			b.notify("note", fmt.Sprintf("✅ #%d aprobada.", it.ID))
			return true
		case isNo(word):
			it := pick(func(*pending.Item) bool { return true })
			b.pending.Resolve(it.ID, pending.Response{Approved: false})
			b.notify("note", fmt.Sprintf("🚫 #%d rechazada.", it.ID))
			return true
		}
	}

	if len(questions) > 0 {
		q := questions[0]
		answer := strings.TrimSpace(text)
		if n, err := strconv.Atoi(answer); err == nil && n >= 1 && n <= len(q.Options) {
			answer = q.Options[n-1]
		}
		b.pending.Resolve(q.ID, pending.Response{Answer: answer})
		return true
	}
	return false
}

func (b *Bridge) badCode() { b.badCodeTo(func(s string) { b.notify("error", s) }) }

// badCodeTo counts a wrong code and tells say; too many in a row trip the kill switch.
func (b *Bridge) badCodeTo(say func(string)) {
	b.mu.Lock()
	b.badCodes++
	n := b.badCodes
	b.mu.Unlock()
	b.Alerts.Send("Código TOTP inválido", fmt.Sprintf("Intento fallido %d/%d desde WhatsApp.", n, maxBadCodes), true)
	if n >= maxBadCodes {
		b.kill(fmt.Sprintf("%d códigos inválidos seguidos", n))
		return
	}
	say(fmt.Sprintf("❌ Código inválido (%d/%d).", n, maxBadCodes))
}

func (b *Bridge) resetBadCodes() {
	b.mu.Lock()
	b.badCodes = 0
	b.mu.Unlock()
}

// Kill is the window's stop-everything button: the same kill switch as /kill.
func (b *Bridge) Kill(reason string) { b.kill(reason) }

// kill is the kill switch: stop everything, reject pending items, stay paused.
func (b *Bridge) kill(reason string) {
	b.mu.Lock()
	b.paused = true
	b.mu.Unlock()
	_ = b.Store.Set(keyPaused, "1")
	b.dropProc(true, "killed")
	if t, _, ok := b.followedTerminal(); ok {
		// What WhatsApp was driving in a terminal stops too, and WhatsApp lets go of it.
		t.Interrupt()
		t.Detach()
	}
	b.stopAllDelegates("killed")
	b.clearAllCodes()
	b.pending.RejectAll("Mark detenido")
	b.Log.Warn("kill switch activated", "reason", reason)
	b.Alerts.Send("Mark detenido", "Kill switch: "+reason, true)
	resume := "Envía /start para reanudar."
	if b.verifier() != nil {
		resume = "Para reanudar envía /start con tu código (ej. /start 123456)."
	}
	b.reply("🛑 Detenido (" + reason + "). Maté la tarea en curso y no acepto trabajo nuevo.\n" + resume)
}

func toolDetail(tool string, input map[string]any) string {
	if tool == "mcp__mark__send_message" {
		to, _ := input["to"].(string)
		text, _ := input["text"].(string)
		return fmt.Sprintf("Mensaje para *%s*:\n«%s»", to, claude.Truncate(text, 600))
	}
	subject := policy.Subject(tool, input)
	if tool == "Bash" || tool == "PowerShell" {
		return tool + ":\n```\n" + claude.Truncate(strings.TrimSpace(subject), 400) + "\n```"
	}
	if subject == "" {
		raw, _ := json.Marshal(input)
		subject = string(raw)
	}
	return tool + ": " + claude.Truncate(subject, 300)
}

var (
	yesWords = map[string]bool{"si": true, "sí": true, "s": true, "yes": true, "y": true, "ok": true, "okay": true,
		"dale": true, "va": true, "sale": true, "aprobado": true, "apruebo": true, "aprueba": true, "👍": true, "✅": true}
	noWords = map[string]bool{"no": true, "n": true, "nel": true, "nop": true, "rechaza": true, "rechazado": true,
		"cancela": true, "cancelar": true, "👎": true, "❌": true}
)

// parseReply extracts the answer word and an optional approval id ("si 3", "#3 no").
func parseReply(text string) (word string, id int) {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(text)))
	if len(fields) == 0 || len(fields) > 2 {
		return "", 0
	}
	clean := func(s string) string { return strings.Trim(s, "#.!¡?¿,") }
	word = clean(fields[0])
	if len(fields) == 2 {
		other := clean(fields[1])
		if n, err := strconv.Atoi(word); err == nil && !isCode(word) {
			word, other = other, strconv.Itoa(n)
		}
		if n, err := strconv.Atoi(other); err == nil {
			id = n
		} else {
			return "", 0
		}
	}
	return word, id
}

func isCode(s string) bool {
	if len(s) != 6 {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func isYes(s string) bool { return yesWords[s] }
func isNo(s string) bool  { return noWords[s] }
