package bridge

import (
	"context"
	"encoding/json"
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
	"mark/internal/grants"
	"mark/internal/mcpserver"
	"mark/internal/policy"
	"mark/internal/store"
	"mark/internal/wa"
	"mark/prompts"
)

// People in the agenda talk to Mark directly once the owner gave them permissions
// and sent them the onboarding. Each one gets an isolated Claude session: none of
// the owner's settings, files, mail or secrets, only the built-in tools and MCP
// connections their permissions open (package grants). The permissions are read
// again on every tool call, by Mark's hook and by approveDelegate, so a change
// applies at once, whatever the session remembers.

// Catalog tells what a connection's tools do (package catalog).
type Catalog interface {
	Attrs(tool string) access.Attrs
	Status(conn string) *catalog.Status
}

// Delegates opens the per-person plumbing the bridge can't build itself.
type Delegates interface {
	// Open starts a person's MCP endpoint (only Mark's approve tool, answered by
	// approve) and writes their --mcp-config with conns. close undoes both.
	Open(personID int64, conns []string, approve mcpserver.ApproveFunc, tools mcpserver.DelegateTools) (mcpConfig string, warnings []string, close func(), err error)
	// RefreshCatalog asks a connection's server for its tools and annotations.
	RefreshCatalog(ctx context.Context, conn string) error
}

const (
	maxDelegateSessions = 4
	maxDenials          = 5
	denialWindow        = 10 * time.Minute
	maxActionsPerHour   = 30
	maxPersonCodeTries  = 3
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
	cwd      string // where its terminal is (cd moves it)
	stale    bool   // permissions changed mid-task: restart once it finishes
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

// personHome is a person's own working folder.
func (b *Bridge) personHome(id int64) string {
	return filepath.Join(b.cfg.DataDir, "people", strconv.FormatInt(id, 10))
}

// grantList reads someone's permissions as stored.
func (b *Bridge) grantList(id int64) []grants.Grant {
	raw, err := b.Store.Grants(id)
	if err != nil {
		b.Log.Error("read grants", "err", err)
		return nil
	}
	out := make([]grants.Grant, 0, len(raw))
	for _, r := range raw {
		if g, err := grants.Parse(r); err == nil {
			out = append(out, g)
		}
	}
	return out
}

// accessOf is what someone may use right now.
func (b *Bridge) accessOf(p store.Person) grants.Set {
	return grants.Resolve(b.grantList(p.ID), b.cfg.FolderOptions(), b.personHome(p.ID))
}

// canUseMark reports whether someone gives Mark orders (instead of having their
// messages forwarded to the owner).
func (b *Bridge) canUseMark(p store.Person) bool {
	return !p.Suspended && !p.Onboarded.IsZero() && !b.accessOf(p).Empty()
}

func (b *Bridge) grantsEnv() grants.Env {
	if b.GrantsEnv != nil {
		return b.GrantsEnv()
	}
	return grants.DefaultEnv(grants.Owner{})
}

// handleDelegateMessage serves someone who may use Mark.
func (b *Bridge) handleDelegateMessage(p store.Person, in wa.Incoming) {
	text := strings.TrimSpace(in.Text)
	if in.Kind == wa.KindText && (isEnvCommand(text) || looksLikeEnv(text)) {
		b.personEnv(p, in) // values: never logged, mirrored or shown to Claude
		return
	}
	if in.Kind == wa.KindText && isCode(text) {
		_ = b.Store.LogContactMessage("in", p.Phone, p.Name, "[código del autenticador]")
		b.mirror(p, true, "[código del autenticador]")
		b.personCode(p, text)
		return
	}
	body := in.Text
	if in.Kind != wa.KindText {
		body = strings.TrimSpace("[" + mediaLabel(in.Kind) + "] " + in.Text)
	}
	if strings.TrimSpace(body) == "" {
		return
	}
	_ = b.Store.LogContactMessage("in", p.Phone, p.Name, body)
	b.mirror(p, true, body)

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
	if strings.EqualFold(text, "/stop") {
		if b.stopDelegate(p.ID, "killed") {
			b.sendToPerson(p, "⏹️ Cancelado.")
		} else {
			b.sendToPerson(p, "No hay nada en curso.")
		}
		return
	}
	b.delegateSubmit(p, text)
}

func (b *Bridge) ownerLabel() string {
	if b.cfg.OwnerName != "" {
		return b.cfg.OwnerName
	}
	return "el dueño de Mark"
}

// delegateSubmit passes text to the person's session, starting it if needed.
func (b *Bridge) delegateSubmit(p store.Person, text string) {
	text = b.takeSessionNotes(p.ID) + text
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
		if s, warnings, err = b.startDelegateLocked(p); err != nil {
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
	if s.runID != 0 {
		_ = b.Store.SetRunPrompt(s.runID, strings.Join(s.prompt, "\n\n"))
	}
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

func (b *Bridge) startDelegateLocked(p store.Person) (*dsession, []string, error) {
	set := b.accessOf(p)
	if set.Empty() {
		return nil, nil, errors.New("no tiene permisos")
	}
	var conns []string
	for _, c := range set.Conns {
		if !b.isCut(c) {
			conns = append(conns, c)
		}
	}
	id := p.ID
	mcpConfig, warnings, closeFn, err := b.Delegates.Open(id, conns, func(ctx context.Context, tool string, input map[string]any) (bool, map[string]any, string) {
		return b.approveDelegate(ctx, id, tool, input)
	}, b.personTools(id))
	if err != nil {
		return nil, nil, err
	}
	workDir := b.personHome(id)
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		closeFn()
		return nil, nil, err
	}
	settings := b.HookSettings
	if b.PersonHook != nil {
		settings = b.PersonHook(id)
	}
	key := delegateKey(id)
	sid, _ := b.Store.Get(key)
	req := claude.Request{
		SessionID:            sid,
		ConfigDir:            b.defaultAccountDir(),
		WorkDir:              workDir,
		SystemPrompt:         prompts.Delegate(b.cfg.OwnerName, b.grantsEnv().Owner.GitHub, p.Name, describeAccess(set, conns, b.grantsEnv().Owner), b.cfg.TeamNotes) + githubLine(p),
		Model:                b.cfg.Claude.Model,
		MCPConfig:            mcpConfig,
		PermissionPromptTool: mcpserver.ApproveTool,
		Isolated:             true,
		Tools:                set.Tools(),
		AddDirs:              set.Dirs(),
		Settings:             settings,
		ExtraEnv:             append(slices.Clone(b.ExtraEnv), b.gitAuthor(p.Name, p.GitHub)...),
	}
	b.dgen++
	gen := b.dgen
	proc, err := b.Runner.Start(b.root, req, func(ev claude.Event) { b.onDelegateEvent(id, gen, ev) })
	if err != nil {
		closeFn()
		return nil, nil, err
	}
	s := &dsession{person: p, proc: proc, gen: gen, close: closeFn, key: key, cwd: workDir}
	b.dsess[id] = s
	raw, _ := b.Store.Grants(id)
	b.Log.Info("delegate session started", "person", p.Name, "access", strings.Join(raw, ","), "resume", sid != "")
	go b.watchDelegate(id, gen, proc, sid != "")
	return s, warnings, nil
}

// describeAccess tells Claude, in the person's session, what it can use.
func describeAccess(set grants.Set, conns []string, o grants.Owner) []string {
	var out []string
	names := make([]string, 0, len(set.Folders))
	for n := range set.Folders {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		out = append(out, fmt.Sprintf("the files in %s and its subfolders (read and edit; nothing outside it)", filepath.ToSlash(set.Folders[n])))
	}
	if len(set.Folders) > 0 {
		out = append(out, "git, "+commandRule("git")+": read-only in the folders above (they are the owner's working copies). "+
			"To change code, clone the repo into your workspace "+filepath.ToSlash(set.Home)+" (cd there; gh repo clone ORG/REPO), "+
			"work on a new branch, commit, git push origin BRANCH and open the PR with gh pr create")
	}
	if set.GitHub.Any() {
		out = append(out, "GitHub (gh), "+commandRule("gh")+": "+accountsEN(set.GitHub, false, o))
	}
	if set.Vercel.Any() {
		out = append(out, "Vercel (vercel), "+commandRule("vercel")+": "+accountsEN(set.Vercel, true, o))
	}
	for _, c := range set.CLIs {
		if info := grants.CLIByKey(c); info != nil {
			out = append(out, fmt.Sprintf("the %s (%s), %s", info.Name, c, commandRule(c)))
		}
	}
	for _, c := range conns {
		out = append(out, "the MCP connection "+c)
	}
	return out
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
		p, key, sent, runID, prompt, stale := s.person, s.key, s.sentText, s.runID, strings.Join(s.prompt, "\n\n"), s.stale
		s.busy, s.runID, s.prompt = false, 0, nil
		if !stale {
			b.armDelegateIdleLocked(id, gen)
		}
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
		if stale { // its permissions changed: the next message starts with the new ones
			b.stopDelegate(id, "ok")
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
		if p, err := b.Store.PersonByPhone(s.person.Phone); err == nil && b.canUseMark(p) && s.busy {
			for _, m := range s.prompt {
				b.delegateSubmit(p, m)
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

// refreshDelegate makes someone's next message start a session with their
// permissions as they are now. A task in progress finishes first: its tool calls
// already follow the new permissions, which are read on every call.
func (b *Bridge) refreshDelegate(id int64) {
	b.dmu.Lock()
	s := b.dsess[id]
	if s != nil && s.busy {
		s.stale = true
		b.dmu.Unlock()
		return
	}
	b.dmu.Unlock()
	b.stopDelegate(id, "ok")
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

// stopDelegatesUsing kills the sessions of people who may use conn.
func (b *Bridge) stopDelegatesUsing(conn string) int {
	b.dmu.Lock()
	var hit []*dsession
	for id, s := range b.dsess {
		if slices.Contains(b.accessOf(s.person).Conns, conn) {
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

// mirror was a copy of each message between someone in the agenda and Mark,
// sent to the owner's chat. It no longer sends anything: the conversation stays
// in the thread (a run per request, each message in contact_messages), where
// the owner reads it without it crowding their own session.
func (b *Bridge) mirror(store.Person, bool, string) {}

// noteDelegate leaves a step of Mark's own in the person's current turn, as a
// line of its trace in the thread (a confirmation with their code, for one),
// instead of writing to the owner's WhatsApp.
func (b *Bridge) noteDelegate(p store.Person, kind, text string) {
	b.Log.Info("delegate note", "person", p.Name, "kind", kind, "text", text)
	var runID int64
	b.dmu.Lock()
	if s := b.dsess[p.ID]; s != nil {
		runID = s.runID
	}
	b.dmu.Unlock()
	if runID == 0 {
		return
	}
	in, _ := json.Marshal(map[string]string{"kind": kind, "text": text})
	_ = b.Store.LogTool(runID, "mark:"+kind, string(in))
}

// sendToPerson writes to someone in the agenda, split like any chat reply, and
// mirrors it to the owner.
func (b *Bridge) sendToPerson(p store.Person, text string) {
	defer b.mirror(p, false, text)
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

// approveDelegate decides a tool call made in someone's session, with their
// permissions as they are at this moment.
func (b *Bridge) approveDelegate(ctx context.Context, id int64, tool string, input map[string]any) (bool, map[string]any, string) {
	b.dmu.Lock()
	s := b.dsess[id]
	cwd := ""
	if s != nil {
		cwd = s.cwd
	}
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
	p, err := b.Store.PersonByPhone(s.person.Phone)
	if err != nil || p.Suspended {
		return false, nil, "This person's access was suspended. Tell them briefly and do nothing else."
	}
	set := b.accessOf(p)
	if p.Onboarded.IsZero() || set.Empty() {
		return false, nil, fmt.Sprintf("%s no longer has any permission. Tell them briefly that they need to ask %s, and stop.", p.Name, b.ownerLabel())
	}
	conn := access.Connection(tool)
	if tool == mcpserver.FindProjectTool || tool == mcpserver.EnvTool || tool == mcpserver.SetEnvTool { // set_env asks their code itself
		return true, input, "" // it only reads, and answers with what they may see
	}
	if conn == "mark" {
		return false, nil, "Not available in this session."
	}
	if conn != "" && b.isCut(conn) {
		return false, nil, fmt.Sprintf("The connection %s was switched off by %s. Tell the person it isn't available now.", conn, b.ownerLabel())
	}
	effect := access.Write
	switch {
	case conn != "":
		var attrs access.Attrs
		if b.Catalog != nil {
			attrs = b.Catalog.Attrs(tool)
		}
		effect = access.Classify(tool, attrs)
	case tool == "Read" || tool == "Glob" || tool == "Grep":
		effect = access.Read
	}
	d := set.Decide(tool, input, cwd, effect, b.grantsEnv())
	own := b.Policy.Evaluate(tool, input, "")
	b.Log.Info("delegate approval", "person", p.Name, "tool", tool, "level", d.Level.String(), "reason", d.Reason, "owner_rule", own.Level)

	counted := d.Level != grants.Free || (tool != "Bash" && effect != access.Read)
	if reason := b.recordUse(p, d.Level == grants.OwnerOnly || own.Level == policy.Deny, counted); reason != "" {
		b.tripPerson(p, reason)
		return false, nil, "Access suspended: " + reason + ". Tell the person briefly and stop."
	}
	detail := toolDetail(tool, input)
	switch {
	case own.Level == policy.Deny:
		return false, nil, fmt.Sprintf("Not allowed (%s). Don't try another way; tell them it needs %s.", orText(own.Reason, "owner's rule"), b.ownerLabel())
	case d.Level == grants.OwnerOnly:
		return false, nil, fmt.Sprintf("Not allowed for %s: %s. Only %s can do this. Don't try another way; tell them in one line.", p.Name, d.Reason, b.ownerLabel())
	case d.Level == grants.PersonCode:
		return b.askPersonCode(ctx, p, input, detail, d.Reason)
	case (own.Level == policy.Ask || own.Level == policy.TOTP) && !ownedByGrants(tool, input):
		// What the owner's rules make the owner confirm, the person confirms with
		// their own code: they act on the owner's behalf, but without asking the owner.
		return b.askPersonCode(ctx, p, input, detail, orText(own.Reason, d.Reason))
	}
	if tool == "Bash" {
		b.followCD(id, input, cwd)
	}
	return true, input, ""
}

func orText(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

// followCD keeps track of where someone's terminal is, to know whose repository a
// command touches.
func (b *Bridge) followCD(id int64, input map[string]any, cwd string) {
	cmd, _ := input["command"].(string)
	words, err := grants.Split(cmd)
	if err != nil || len(words) != 2 || words[0] != "cd" {
		return
	}
	dir := words[1]
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(cwd, dir)
	}
	b.dmu.Lock()
	if s := b.dsess[id]; s != nil {
		s.cwd = filepath.Clean(dir)
	}
	b.dmu.Unlock()
}

// recordUse counts what someone asks for and returns why to suspend them, if they
// crossed a limit: too many changes in an hour, or too many refusals in a row.
func (b *Bridge) recordUse(p store.Person, denied, counted bool) string {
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
	if denied {
		u.denials = append(u.denials, now)
		if len(u.denials) >= maxDenials {
			u.denials = nil
			return fmt.Sprintf("%d intentos bloqueados en %s", maxDenials, human(denialWindow))
		}
	}
	if counted {
		u.acts = append(u.acts, now)
		if len(u.acts) > maxActionsPerHour {
			u.acts = nil
			return fmt.Sprintf("más de %d cambios en una hora", maxActionsPerHour)
		}
	}
	return ""
}

// tripPerson suspends someone automatically and tells everyone who should know.
func (b *Bridge) tripPerson(p store.Person, reason string) {
	b.setCodeOK(p.ID, false)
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

// ownedByGrants reports whether a call's level is fully set by the person's
// permissions, so the owner's own "ask first" rules (meant for the owner's
// sessions: personal folders, git in general) don't add a code on top: editing
// files in a folder they were given, and git, which only writes in their clone.
func ownedByGrants(tool string, input map[string]any) bool {
	if slices.Contains(grants.FileTools, tool) {
		return true
	}
	if tool == "Bash" {
		cmd, _ := input["command"].(string)
		if w, err := grants.Split(cmd); err == nil && len(w) > 0 && strings.EqualFold(strings.TrimSuffix(filepath.Base(w[0]), ".exe"), "git") {
			return true
		}
	}
	return false
}

// githubLine tells the person's session who they are on GitHub.
func githubLine(p store.Person) string {
	if p.GitHub == "" {
		return ""
	}
	return fmt.Sprintf("\n%s's GitHub login is %s: their PRs and commits are authored by %s.\n", p.Name, p.GitHub, p.GitHub)
}
