package bridge

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"mark/internal/access"
	"mark/internal/catalog"
	"mark/internal/chat"
	"mark/internal/claude"
	"mark/internal/mcpserver"
	"mark/internal/pending"
	"mark/internal/store"
	"mark/internal/wa"
	"mark/prompts"
)

// People in the agenda talk to Mark directly. Each one gets an isolated Claude
// session: no built-in tools, none of the owner's settings, files, mail or
// secrets, and only the MCP connections of their role. Every tool call goes
// through approveDelegate, which applies the role (package access) and asks the
// owner when the role says so.

// Catalog tells what a connection's tools do (package catalog).
type Catalog interface {
	Attrs(tool string) access.Attrs
	Status(conn string) *catalog.Status
}

// Delegates opens the per-person plumbing the bridge can't build itself.
type Delegates interface {
	// Open starts a person's MCP endpoint (only Mark's approve tool, answered by
	// approve) and writes their --mcp-config with conns. close undoes both.
	Open(personID int64, conns []string, approve mcpserver.ApproveFunc) (mcpConfig string, warnings []string, close func(), err error)
	// RefreshCatalog asks a connection's server for its tools and annotations.
	RefreshCatalog(ctx context.Context, conn string) error
}

const (
	maxDelegateSessions = 4
	maxDenials          = 5
	denialWindow        = 10 * time.Minute
	// CutPrefix marks a connection switched off for everyone (kv key cut:<name>).
	CutPrefix = "cut:"
)

type dsession struct {
	person   store.Person
	proc     claude.Process
	gen      int
	close    func()
	key      string
	busy     bool
	sentText bool
	runID    int64
	prompt   []string
	idle     *time.Timer
}

type usage struct{ acts, denials []time.Time }

func delegateKey(id int64) string { return "dsession:" + strconv.FormatInt(id, 10) }

// isCut reports whether the owner switched a connection off.
func (b *Bridge) isCut(conn string) bool {
	v, _ := b.Store.Get(CutPrefix + conn)
	return v != ""
}

// cuts lists the connections switched off.
func (b *Bridge) cuts() []string {
	keys, _ := b.Store.KeysWithPrefix(CutPrefix)
	return keys
}

// personFor finds the agenda entry of a sender ("" phone never matches).
func (b *Bridge) personFor(phone string) (store.Person, bool) {
	if phone == "" || b.Delegates == nil {
		return store.Person{}, false
	}
	p, err := b.Store.PersonByPhone(canonical(phone))
	return p, err == nil
}

// handleDelegateMessage serves someone in the agenda.
func (b *Bridge) handleDelegateMessage(p store.Person, in wa.Incoming) {
	body := in.Text
	if in.Kind != wa.KindText {
		body = strings.TrimSpace("[" + mediaLabel(in.Kind) + "] " + in.Text)
	}
	if strings.TrimSpace(body) == "" {
		return
	}
	_ = b.Store.LogContactMessage("in", p.Phone, p.Name, body)

	role := b.cfg.Roles[p.Role]
	if role == nil {
		b.Log.Warn("person has an unknown role; forwarding as a contact message", "role", p.Role)
		b.reply(fmt.Sprintf("💬 *%s* (rol %q no existe en la config):\n%s", p.Name, p.Role, claude.Truncate(body, 1500)))
		return
	}
	b.mu.Lock()
	paused := b.paused
	b.mu.Unlock()
	if paused {
		b.sendToPerson(p, "Mark está en pausa por ahora. Intenta más tarde o escríbele directo a "+b.ownerLabel()+".")
		return
	}
	if in.Kind != wa.KindText {
		b.sendToPerson(p, "Por ahora solo entiendo mensajes de texto.")
		return
	}
	text := strings.TrimSpace(in.Text)
	if strings.EqualFold(text, "/stop") {
		if b.stopDelegate(p.ID, "killed") {
			b.sendToPerson(p, "⏹️ Cancelado.")
		} else {
			b.sendToPerson(p, "No hay nada en curso.")
		}
		return
	}
	b.delegateSubmit(p, role, text)
}

func (b *Bridge) ownerLabel() string {
	if b.cfg.OwnerName != "" {
		return b.cfg.OwnerName
	}
	return "el dueño de Mark"
}

// delegateSubmit passes text to the person's session, starting it if needed.
func (b *Bridge) delegateSubmit(p store.Person, role *access.Role, text string) {
	b.dmu.Lock()
	s := b.dsess[p.ID]
	var warnings []string
	if s == nil {
		if len(b.dsess) >= maxDelegateSessions {
			b.dmu.Unlock()
			b.sendToPerson(p, "Mark está atendiendo a otras personas. Intenta en unos minutos.")
			return
		}
		var err error
		if s, warnings, err = b.startDelegateLocked(p, role); err != nil {
			b.dmu.Unlock()
			b.Log.Error("start delegate session", "person", p.Name, "err", err)
			b.sendToPerson(p, "⚠️ No pude iniciar tu sesión. Ya le avisé a "+b.ownerLabel()+".")
			b.reply(fmt.Sprintf("⚠️ No pude iniciar la sesión de *%s*: %s", p.Name, claude.Truncate(err.Error(), 300)))
			return
		}
	}
	if !s.busy {
		s.busy, s.sentText, s.prompt = true, false, nil
		sid, _ := b.Store.Get(s.key)
		runID, err := b.Store.StartRun(b.cfg.Claude.DefaultAccount, "@"+p.Name, sid, "", "delegate")
		if err != nil {
			b.Log.Error("start run", "err", err)
		}
		s.runID = runID
	}
	s.prompt = append(s.prompt, text)
	if s.idle != nil {
		s.idle.Stop()
		s.idle = nil
	}
	proc := s.proc
	b.dmu.Unlock()

	if len(warnings) > 0 {
		b.reply(fmt.Sprintf("⚠️ Sesión de *%s* sin algunas conexiones:\n%s", p.Name, strings.Join(warnings, "\n")))
	}
	if err := proc.Send(text); err != nil {
		b.Log.Error("send to delegate session", "person", p.Name, "err", err)
		b.sendToPerson(p, "⚠️ No pude pasarle tu mensaje a Mark. Intenta de nuevo.")
	}
}

func (b *Bridge) startDelegateLocked(p store.Person, role *access.Role) (*dsession, []string, error) {
	var conns []string
	for _, c := range role.Connections {
		if !b.isCut(c) {
			conns = append(conns, c)
		}
	}
	id := p.ID
	mcpConfig, warnings, closeFn, err := b.Delegates.Open(id, conns, func(ctx context.Context, tool string, input map[string]any) (bool, map[string]any, string) {
		return b.approveDelegate(ctx, id, tool, input)
	})
	if err != nil {
		return nil, nil, err
	}
	workDir := filepath.Join(b.cfg.DataDir, "people", strconv.FormatInt(id, 10))
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		closeFn()
		return nil, nil, err
	}
	key := delegateKey(id)
	sid, _ := b.Store.Get(key)
	req := claude.Request{
		SessionID:            sid,
		ConfigDir:            b.defaultAccountDir(),
		WorkDir:              workDir,
		SystemPrompt:         prompts.Delegate(b.cfg.OwnerName, p.Name, p.Role, role.Description, conns),
		Model:                b.cfg.Claude.Model,
		MCPConfig:            mcpConfig,
		PermissionPromptTool: mcpserver.ApproveTool,
		Isolated:             true,
		Settings:             b.HookSettings,
		ExtraEnv:             b.ExtraEnv,
	}
	b.dgen++
	gen := b.dgen
	proc, err := b.Runner.Start(b.root, req, func(ev claude.Event) { b.onDelegateEvent(id, gen, ev) })
	if err != nil {
		closeFn()
		return nil, nil, err
	}
	s := &dsession{person: p, proc: proc, gen: gen, close: closeFn, key: key}
	b.dsess[id] = s
	b.Log.Info("delegate session started", "person", p.Name, "role", p.Role, "resume", sid != "")
	go b.watchDelegate(id, gen, proc, sid != "")
	return s, warnings, nil
}

func (b *Bridge) onDelegateEvent(id int64, gen int, ev claude.Event) {
	b.dmu.Lock()
	s := b.dsess[id]
	if s == nil || s.gen != gen {
		b.dmu.Unlock()
		return
	}
	switch ev.Kind {
	case claude.EventInit:
		key := s.key
		b.dmu.Unlock()
		if ev.SessionID != "" {
			_ = b.Store.Set(key, ev.SessionID)
		}
	case claude.EventTool:
		runID := s.runID
		b.dmu.Unlock()
		if runID != 0 {
			_ = b.Store.LogTool(runID, ev.ToolName, ev.ToolInput)
		}
	case claude.EventText:
		s.sentText = true
		p := s.person
		b.dmu.Unlock()
		b.sendToPerson(p, ev.Text)
	case claude.EventResult:
		p, key, sent, runID, prompt := s.person, s.key, s.sentText, s.runID, strings.Join(s.prompt, "\n\n")
		s.busy, s.runID, s.prompt = false, 0, nil
		b.armDelegateIdleLocked(id, gen)
		b.dmu.Unlock()
		res := ev.Result
		if res.SessionID != "" {
			_ = b.Store.Set(key, res.SessionID)
		}
		status, errText := "ok", ""
		switch {
		case res.IsError:
			status, errText = "error", res.Text
			b.sendToPerson(p, "⚠️ Algo falló de mi lado. Intenta de nuevo en un momento.")
		case !sent && strings.TrimSpace(res.Text) != "":
			b.sendToPerson(p, res.Text)
		}
		if runID != 0 {
			_ = b.Store.FinishRun(runID, prompt, status, res.SessionID, res.CostUSD, errText)
		}
	default:
		b.dmu.Unlock()
	}
}

func (b *Bridge) armDelegateIdleLocked(id int64, gen int) {
	s := b.dsess[id]
	if s.idle != nil {
		s.idle.Stop()
	}
	s.idle = time.AfterFunc(b.cfg.Chat.IdleTimeout, func() {
		b.dmu.Lock()
		s := b.dsess[id]
		if s == nil || s.gen != gen || s.busy {
			b.dmu.Unlock()
			return
		}
		delete(b.dsess, id)
		b.dmu.Unlock()
		s.close()
		s.proc.Close()
	})
}

// watchDelegate cleans up a session whose process exits on its own.
func (b *Bridge) watchDelegate(id int64, gen int, proc claude.Process, resumed bool) {
	<-proc.Done()
	err := proc.Err()
	b.dmu.Lock()
	s := b.dsess[id]
	if s == nil || s.gen != gen {
		b.dmu.Unlock()
		return
	}
	delete(b.dsess, id)
	if s.idle != nil {
		s.idle.Stop()
	}
	b.dmu.Unlock()
	s.close()
	b.pending.RejectPerson(s.person.Name, "la sesión se cerró")

	switch {
	case errors.Is(err, claude.ErrSessionNotFound) && resumed:
		_ = b.Store.Delete(s.key)
		if s.runID != 0 {
			_ = b.Store.FinishRun(s.runID, strings.Join(s.prompt, "\n\n"), "error", "", 0, err.Error())
		}
		if role := b.cfg.Roles[s.person.Role]; role != nil && s.busy {
			for _, m := range s.prompt {
				b.delegateSubmit(s.person, role, m)
			}
		}
	case s.busy:
		if s.runID != 0 {
			_ = b.Store.FinishRun(s.runID, strings.Join(s.prompt, "\n\n"), "error", "", 0, errString(err))
		}
		b.sendToPerson(s.person, "⚠️ Se me cerró la sesión a mitad de la tarea. Intenta de nuevo.")
	}
}

// stopDelegate kills one person's session. It reports whether a task was running.
func (b *Bridge) stopDelegate(id int64, status string) bool {
	b.dmu.Lock()
	s := b.dsess[id]
	delete(b.dsess, id)
	b.dmu.Unlock()
	if s == nil {
		return false
	}
	b.endDelegate(s, status)
	return s.busy
}

// stopAllDelegates kills every session run for someone in the agenda.
func (b *Bridge) stopAllDelegates(status string) int {
	b.dmu.Lock()
	all := make([]*dsession, 0, len(b.dsess))
	for id, s := range b.dsess {
		all = append(all, s)
		delete(b.dsess, id)
	}
	b.dmu.Unlock()
	for _, s := range all {
		b.endDelegate(s, status)
	}
	return len(all)
}

// stopDelegatesUsing kills the sessions whose role reaches conn.
func (b *Bridge) stopDelegatesUsing(conn string) int {
	b.dmu.Lock()
	var hit []*dsession
	for id, s := range b.dsess {
		if r := b.cfg.Roles[s.person.Role]; r == nil || r.Uses(conn) {
			hit = append(hit, s)
			delete(b.dsess, id)
		}
	}
	b.dmu.Unlock()
	for _, s := range hit {
		b.endDelegate(s, "killed")
	}
	return len(hit)
}

func (b *Bridge) endDelegate(s *dsession, status string) {
	if s.idle != nil {
		s.idle.Stop()
	}
	b.pending.RejectPerson(s.person.Name, "sesión detenida")
	s.proc.Kill()
	s.close()
	if s.busy && s.runID != 0 {
		_ = b.Store.FinishRun(s.runID, strings.Join(s.prompt, "\n\n"), status, "", 0, "")
	}
}

// sendToPerson writes to someone in the agenda, split like any chat reply.
func (b *Bridge) sendToPerson(p store.Person, text string) {
	parts := chat.Split(chat.Format(text), b.cfg.Chat.MaxMessageChars, b.cfg.Chat.MaxMessages)
	b.sendMu.Lock()
	defer b.sendMu.Unlock()
	for i, part := range parts {
		if b.root.Err() != nil {
			return
		}
		if i > 0 {
			time.Sleep(400 * time.Millisecond)
		}
		if err := b.Messenger.SendTo(b.root, p.Phone, part); err != nil {
			b.Log.Error("send to person", "person", p.Name, "err", err)
			return
		}
		_ = b.Store.LogContactMessage("out", p.Phone, p.Name, part)
	}
}

// approveDelegate decides a tool call made in someone's session.
func (b *Bridge) approveDelegate(ctx context.Context, id int64, tool string, input map[string]any) (bool, map[string]any, string) {
	b.dmu.Lock()
	s := b.dsess[id]
	b.dmu.Unlock()
	if s == nil {
		return false, nil, "This session was stopped. Do nothing else."
	}
	b.mu.Lock()
	paused := b.paused
	b.mu.Unlock()
	if paused {
		return false, nil, "Mark is stopped. Do nothing else."
	}
	// Re-read the agenda on every call: a suspension takes effect immediately.
	p, err := b.Store.PersonByPhone(s.person.Phone)
	if err != nil || p.Suspended {
		return false, nil, "This person's access was suspended. Tell them briefly and do nothing else."
	}
	role := b.cfg.Roles[p.Role]
	if role == nil {
		return false, nil, "This person has no valid role. Do nothing else."
	}

	var attrs access.Attrs
	if b.Catalog != nil {
		attrs = b.Catalog.Attrs(tool)
	}
	d := role.Decide(access.Request{
		Tool: tool, Input: input, Attrs: attrs, Cut: b.isCut,
		OwnerRule: b.Policy.Evaluate(tool, input, ""),
	})
	b.Log.Info("delegate approval", "person", p.Name, "role", p.Role, "tool", tool, "effect", d.Effect, "level", d.Level, "reason", d.Reason)

	if reason := b.recordUse(p, role, d); reason != "" {
		b.tripPerson(p, reason)
		return false, nil, "Access suspended: " + reason + ". Tell the person briefly and stop."
	}
	detail := toolDetail(tool, input)
	switch d.Level {
	case access.Allow:
		return true, input, ""
	case access.Notify:
		b.reply(fmt.Sprintf("ℹ️ *%s* (%s) · %s\n%s", p.Name, p.Role, d.Reason, detail))
		return true, input, ""
	case access.Deny:
		return false, nil, fmt.Sprintf("Not allowed for %s's role (%s). Don't try another way; tell them it needs %s.", p.Name, d.Reason, b.ownerLabel())
	}

	needTOTP := d.Level == access.TOTP
	if needTOTP && b.verifier() == nil {
		b.reply(fmt.Sprintf("🔐 Bloqueé una acción crítica de *%s* (%s): no hay app autenticadora. En la PC ejecuta `mark totp-setup`.", p.Name, d.Reason))
		return false, nil, "Blocked: it needs the owner's authenticator code, which is not set up. Tell the person it can't be done now."
	}
	item := b.pending.Add(&pending.Item{
		Kind: pending.Approval, NeedTOTP: needTOTP, Tool: tool, Detail: detail, Reason: d.Reason, Person: p.Name,
	})
	var sb strings.Builder
	fmt.Fprintf(&sb, "🔐 *Aprobación #%d* · *%s* (%s) · %s\n%s", item.ID, p.Name, p.Role, d.Reason, detail)
	if needTOTP {
		fmt.Fprintf(&sb, "\nResponde con tu código (o *no %d*).", item.ID)
	} else {
		fmt.Fprintf(&sb, "\nResponde *si %d* o *no %d*.", item.ID, item.ID)
	}
	b.reply(sb.String())

	timer := time.NewTimer(b.cfg.Permissions.Timeout)
	defer timer.Stop()
	select {
	case r := <-item.Wait():
		if r.Approved {
			if needTOTP {
				b.Alerts.Send("Acción crítica aprobada", p.Name+": "+detail, true)
			}
			return true, input, ""
		}
		msg := b.ownerLabel() + " did not approve this action."
		if r.Reason != "" {
			msg += " (" + r.Reason + ")"
		}
		return false, nil, msg + " Tell the person; don't try another way."
	case <-ctx.Done():
		b.pending.Remove(item.ID)
		return false, nil, "Approval cancelled."
	case <-timer.C:
		b.pending.Remove(item.ID)
		b.reply(fmt.Sprintf("⌛ La aprobación #%d de *%s* expiró y la rechacé.", item.ID, p.Name))
		return false, nil, b.ownerLabel() + " did not answer in time; the action was not done. Tell the person they can try later."
	}
}

// recordUse counts what someone asks for and returns why to suspend them, if they
// crossed a limit: too many changes in an hour, or too many refusals in a row.
func (b *Bridge) recordUse(p store.Person, role *access.Role, d access.Decision) string {
	now := time.Now()
	b.dmu.Lock()
	defer b.dmu.Unlock()
	u := b.usage[p.ID]
	if u == nil {
		u = &usage{}
		b.usage[p.ID] = u
	}
	prune := func(ts []time.Time, window time.Duration) []time.Time {
		i := 0
		for i < len(ts) && now.Sub(ts[i]) > window {
			i++
		}
		return ts[i:]
	}
	u.acts = prune(u.acts, time.Hour)
	u.denials = prune(u.denials, denialWindow)
	if d.Level == access.Deny {
		u.denials = append(u.denials, now)
		if len(u.denials) >= maxDenials {
			u.denials = nil
			return fmt.Sprintf("%d intentos bloqueados en %s", maxDenials, human(denialWindow))
		}
	}
	if d.Effect != access.Read {
		u.acts = append(u.acts, now)
		if len(u.acts) > role.MaxActionsPerHour {
			u.acts = nil
			return fmt.Sprintf("más de %d cambios en una hora", role.MaxActionsPerHour)
		}
	}
	return ""
}

// tripPerson suspends someone automatically and tells everyone who should know.
func (b *Bridge) tripPerson(p store.Person, reason string) {
	if err := b.Store.Suspend(p.Name, "automático: "+reason); err != nil {
		b.Log.Error("suspend person", "err", err)
	}
	go b.stopDelegate(p.ID, "killed") // not inline: we're inside this session's own tool call
	b.Log.Warn("person suspended automatically", "person", p.Name, "reason", reason)
	b.Alerts.Send("Persona suspendida", p.Name+": "+reason, true)
	resume := "/resume " + p.Name
	if b.verifier() != nil {
		resume += " CÓDIGO"
	}
	b.reply(fmt.Sprintf("🛑 Suspendí a *%s* automáticamente: %s.\nRevisa y, si todo está bien: %s", p.Name, reason, resume))
	b.sendToPerson(p, "Pausé tu acceso a Mark por seguridad. "+b.ownerLabel()+" ya está enterado.")
}

// delegateSessions lists who has a live session.
func (b *Bridge) delegateSessions() []string {
	b.dmu.Lock()
	defer b.dmu.Unlock()
	var names []string
	for _, s := range b.dsess {
		names = append(names, s.person.Name)
	}
	slices.Sort(names)
	return names
}

// defaultAccountDir is the Claude config directory team sessions run under.
func (b *Bridge) defaultAccountDir() string {
	acc, _ := b.cfg.Account(b.cfg.Claude.DefaultAccount)
	return acc.ConfigDir
}
