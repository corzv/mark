package bridge

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"mark/internal/catalog"
	"mark/internal/config"
	"mark/internal/grants"
	"mark/internal/pending"
	"mark/internal/store"
)

func canonical(p string) string { return config.CanonicalPhone(p) }

const agendaHelp = `*Agenda* (las personas que Mark conoce)
/agenda · lista contactos, permisos y estado
/agenda add NOMBRE NÚMERO · Mark lo reconoce y puede escribirle (no le avisa nada)
/agenda rm NOMBRE
Los permisos y el onboarding se dan desde la agenda en la ventana de Mark.
/suspend NOMBRE|todos · corta su acceso al instante
/resume NOMBRE|todos [código] · se lo devuelve
/cut CONEXIÓN · apaga una conexión para todos (tú incluido)
/uncut CONEXIÓN [código]
/catalog [CONEXIÓN] · qué hace cada herramienta (con conexión: la vuelve a leer)
/env + tu .env pegado · Mark guarda los valores y Claude solo ve los nombres; dile a qué proyecto van`

// requireCode checks the authenticator code at the end of args, when one is set
// up. Giving access is as sensitive as using it. It returns args without the code.
func (b *Bridge) requireCode(say func(string), args []string, usage string) ([]string, bool) {
	v := b.verifier()
	if v == nil {
		return args, true
	}
	if len(args) == 0 || !isCode(args[len(args)-1]) {
		say("Esto da acceso: agrega tu código de la app autenticadora al final.\n" + usage)
		return nil, false
	}
	if !v.Verify(args[len(args)-1]) {
		if v.Reused(args[len(args)-1]) {
			say("Ese código ya se usó: espera el siguiente de tu app (cambia cada 30 s).")
			return nil, false
		}
		b.badCodeTo(say)
		return nil, false
	}
	b.resetBadCodes()
	return args[:len(args)-1], true
}

func (b *Bridge) agendaCommand(say func(string), args []string) {
	if b.Delegates == nil {
		say("La agenda no está disponible en esta instalación.")
		return
	}
	if len(args) == 0 {
		say(b.agendaText())
		return
	}
	sub, rest := strings.ToLower(args[0]), args[1:]
	switch sub {
	case "add", "agrega", "alta":
		const usage = "Uso: /agenda add NOMBRE NÚMERO\nMark lo reconoce y puede escribirle si se lo pides; no le avisa nada. Los permisos se dan desde la ventana."
		code := ""
		if len(rest) >= 3 && isCode(rest[len(rest)-1]) {
			code, rest = rest[len(rest)-1], rest[:len(rest)-1]
		}
		if len(rest) < 2 {
			say(usage)
			return
		}
		// The number may come with spaces (+52 1 55 1234 5678): everything after the name.
		p, err := b.SavePerson(rest[0], strings.Join(rest[1:], ""), code)
		if err != nil {
			say(personErr(err, usage))
			return
		}
		say(fmt.Sprintf("📇 *%s* (%s) está en la agenda: Mark lo conoce y puede escribirle. No le avisé nada.", p.Name, displayPhone(p.Phone)))
	case "rm", "remove", "quita", "baja":
		if len(rest) == 0 {
			say("Uso: /agenda rm NOMBRE")
			return
		}
		name := strings.Join(rest, " ") // names may have spaces
		p, err := b.RemovePerson(name)
		if err != nil {
			say(agendaErr(err, name))
			return
		}
		say(fmt.Sprintf("🗑️ Quité a *%s* de la agenda. Sus mensajes vuelven a llegarte como de cualquier contacto.", p.Name))
	default:
		say(agendaHelp)
	}
}

// RemovePerson takes someone out of the agenda, with their permissions and authenticator.
func (b *Bridge) RemovePerson(name string) (store.Person, error) {
	p, err := b.Store.PersonByName(name)
	if err != nil {
		return p, err
	}
	auth, _ := b.Store.PersonAuth(p.ID)
	b.deleteQR(auth)
	if err := b.Store.RemovePerson(p.Name); err != nil {
		return p, err
	}
	b.stopDelegate(p.ID, "killed")
	_ = b.Store.Delete(delegateKey(p.ID))
	if b.Vault != nil {
		_ = b.Vault.Delete(personSecretName(p.ID))
	}
	b.forgetVerifier(p.ID)
	// Their pictures go with them.
	_ = os.Remove(b.waAvatar(p.ID))
	_ = os.Remove(b.githubAvatar(p.ID))
	_ = b.Store.Delete(avatarKey(p.ID))
	b.contactsChanged()
	return p, nil
}

func agendaErr(err error, name string) string {
	if errors.Is(err, store.ErrNoPerson) {
		return fmt.Sprintf("No hay nadie llamado %q en la agenda. Envía /agenda para ver la lista.", name)
	}
	return "⚠️ " + err.Error()
}

// personState is a short description of where someone stands.
func (b *Bridge) personState(p store.Person, set grants.Set, live bool) string {
	auth, _ := b.Store.PersonAuth(p.ID)
	switch {
	case p.Suspended && p.Reason != "":
		return "suspendido (" + p.Reason + ")"
	case p.Suspended:
		return "suspendido"
	case set.Empty():
		return "contacto"
	case p.Onboarded.IsZero():
		return "permisos sin enviar"
	case live:
		return "en sesión"
	case auth.State == store.AuthPending:
		return "activo, autenticador sin activar"
	case auth.State == store.AuthExpired:
		return "activo, QR vencido"
	}
	return "activo"
}

func (b *Bridge) agendaText() string {
	people, err := b.Store.People()
	if err != nil {
		return "⚠️ " + err.Error()
	}
	var sb strings.Builder
	sb.WriteString("*Agenda*\n")
	if len(people) == 0 {
		sb.WriteString("Nadie todavía. Agrega con /agenda add NOMBRE NÚMERO.\n")
	}
	live := b.delegateSessions()
	for _, p := range people {
		set := b.accessOf(p)
		perms := strings.Join(accessLines(set, b.grantsEnv().Owner, firstName(b.ownerLabel())), ", ")
		if perms == "" {
			perms = "sin permisos"
		}
		fmt.Fprintf(&sb, "%s *%s* · %s · %s · %s\n", ledFor(p), p.Name, displayPhone(p.Phone), strings.ReplaceAll(perms, "*", ""), b.personState(p, set, slices.Contains(live, p.Name)))
	}
	if cuts := b.cuts(); len(cuts) > 0 {
		sb.WriteString("\n✂️ Conexiones cortadas: " + strings.Join(cuts, ", ") + "\n")
	}
	sb.WriteString("\n/agenda help para ver los comandos.")
	return sb.String()
}

func ledFor(p store.Person) string {
	if p.Suspended {
		return "🔴"
	}
	return "🟢"
}

// byOwner is the reason of a suspension the owner made (/suspend, the window).
const byOwner = "suspendido por ti"

func (b *Bridge) suspendCommand(say func(string), args []string) {
	if b.Delegates == nil || len(args) == 0 {
		say("Uso: /suspend NOMBRE o /suspend todos")
		return
	}
	args = []string{strings.Join(args, " ")}
	if strings.EqualFold(args[0], "todos") || strings.EqualFold(args[0], "all") {
		n, err := b.Store.SuspendAll(byOwner)
		if err != nil {
			say("⚠️ " + err.Error())
			return
		}
		stopped := b.stopAllDelegates("killed")
		b.clearAllCodes()
		b.pending.RejectWhere("acceso suspendido", func(it *pending.Item) bool { return it.Person != "" })
		b.Alerts.Send("Agenda suspendida", fmt.Sprintf("%d personas suspendidas, %d sesiones detenidas.", n, stopped), true)
		say(fmt.Sprintf("🔴 Suspendí a todos (%d) y detuve %d sesiones. Solo tú le das órdenes a Mark.", n, stopped))
		return
	}
	p, err := b.Store.PersonByName(args[0])
	if err == nil {
		err = b.Store.Suspend(p.Name, byOwner)
	}
	if err != nil {
		say(agendaErr(err, args[0]))
		return
	}
	b.stopDelegate(p.ID, "killed")
	b.setCodeOK(p.ID, false)
	b.Alerts.Send("Persona suspendida", p.Name+" (por ti).", true)
	say(fmt.Sprintf("🔴 *%s* suspendido. Sus mensajes te llegan como de cualquier contacto.", p.Name))
}

func (b *Bridge) resumeCommand(say func(string), args []string) {
	const usage = "Uso: /resume NOMBRE|todos [código]"
	args, ok := b.requireCode(say, args, usage)
	if !ok {
		return
	}
	if b.Delegates == nil || len(args) == 0 {
		say(usage)
		return
	}
	args = []string{strings.Join(args, " ")}
	if strings.EqualFold(args[0], "todos") || strings.EqualFold(args[0], "all") {
		// Back on, everyone the owner cut; whoever Mark suspended by itself (too many
		// refusals, wrong codes) stays off until the owner looks at them one by one.
		people, err := b.Store.People()
		if err != nil {
			say("⚠️ " + err.Error())
			return
		}
		var back, kept int
		for _, p := range people {
			if !p.Suspended {
				continue
			}
			if p.Reason != byOwner {
				kept++
				continue
			}
			if b.Store.Unsuspend(p.Name) == nil {
				b.dmu.Lock()
				delete(b.usage, p.ID)
				b.dmu.Unlock()
				back++
			}
		}
		b.Alerts.Send("Agenda reactivada", fmt.Sprintf("%d personas reactivadas.", back), true)
		msg := fmt.Sprintf("🟢 Reactivé a %d con sus mismos permisos.", back)
		if kept > 0 {
			msg += fmt.Sprintf(" %d siguen suspendidos porque Mark los cortó solo: reactívalos uno por uno.", kept)
		}
		say(msg)
		return
	}
	p, err := b.Store.PersonByName(args[0])
	if err == nil {
		err = b.Store.Unsuspend(p.Name)
	}
	if err != nil {
		say(agendaErr(err, args[0]))
		return
	}
	b.dmu.Lock()
	delete(b.usage, p.ID)
	b.dmu.Unlock()
	b.Alerts.Send("Persona reactivada", p.Name, true)
	say(fmt.Sprintf("🟢 *%s* reactivado con sus mismos permisos.", p.Name))
}

func (b *Bridge) knownConnection(name string) bool {
	for _, c := range b.cfg.ConnectionList() {
		if c.Name == name {
			return true
		}
	}
	return false
}

func (b *Bridge) connectionNames() []string {
	names := make([]string, 0, len(b.cfg.ConnectionList()))
	for _, c := range b.cfg.ConnectionList() {
		names = append(names, c.Name)
	}
	return names
}

func (b *Bridge) cutCommand(say func(string), args []string) {
	if len(args) != 1 {
		say("Uso: /cut CONEXIÓN. Conexiones: " + strings.Join(b.connectionNames(), ", "))
		return
	}
	name := args[0]
	if !b.knownConnection(name) {
		say(fmt.Sprintf("No conozco la conexión %q. Conexiones: %s", name, strings.Join(b.connectionNames(), ", ")))
		return
	}
	if err := b.Store.Set(CutPrefix+name, time.Now().Format(time.RFC3339)); err != nil {
		say("⚠️ " + err.Error())
		return
	}
	stopped := b.stopDelegatesUsing(name)
	ownerStopped := b.dropProc(true, "killed") // its next session is built without the connection
	b.Log.Warn("connection cut", "connection", name)
	b.Alerts.Send("Conexión cortada", name, true)
	msg := fmt.Sprintf("✂️ Corté *%s* para todos. Detuve %d sesiones del equipo", name, stopped)
	if ownerStopped {
		msg += " y tu tarea en curso"
	}
	msg += ".\nOjo: esto apaga la conexión en Mark. Si sospechas que el token se filtró, revócalo también en el servicio."
	say(msg)
}

func (b *Bridge) uncutCommand(say func(string), args []string) {
	const usage = "Uso: /uncut CONEXIÓN [código]"
	args, ok := b.requireCode(say, args, usage)
	if !ok {
		return
	}
	if len(args) != 1 {
		say(usage)
		return
	}
	if !b.isCut(args[0]) {
		say(fmt.Sprintf("*%s* no estaba cortada.", args[0]))
		return
	}
	_ = b.Store.Delete(CutPrefix + args[0])
	b.dropProc(false, "ok")
	b.Alerts.Send("Conexión restaurada", args[0], true)
	say(fmt.Sprintf("🔌 *%s* vuelve a estar disponible.", args[0]))
}

// grantedConnections are the MCP connections someone in the agenda may use.
func (b *Bridge) grantedConnections() []string {
	var used []string
	people, _ := b.Store.People()
	for _, p := range people {
		for _, c := range b.accessOf(p).Conns {
			if !slices.Contains(used, c) {
				used = append(used, c)
			}
		}
	}
	slices.Sort(used)
	return used
}

func (b *Bridge) catalogCommand(say func(string), args []string) {
	if b.Catalog == nil {
		say("El catálogo no está disponible.")
		return
	}
	if len(args) == 1 {
		name := args[0]
		if !b.knownConnection(name) {
			say(fmt.Sprintf("No conozco la conexión %q.", name))
			return
		}
		if b.Delegates != nil {
			ctx, cancel := context.WithTimeout(b.root, 90*time.Second)
			err := b.Delegates.RefreshCatalog(ctx, name)
			cancel()
			if err != nil {
				b.Log.Warn("catalog refresh", "err", err)
			}
		}
		say(catalog.Summary(name, b.Catalog.Status(name), b.isCut(name)) + "\n\n" + catalogLegend)
		return
	}
	used := b.grantedConnections()
	if len(used) == 0 {
		say("Nadie de la agenda usa conexiones todavía. Para ver una: /catalog CONEXIÓN.")
		return
	}
	parts := make([]string, 0, len(used)+1)
	for _, c := range used {
		parts = append(parts, catalog.Summary(c, b.Catalog.Status(c), b.isCut(c)))
	}
	parts = append(parts, catalogLegend)
	say(strings.Join(parts, "\n\n"))
}

const catalogLegend = "[R] solo lectura · [D] destructiva · [I] idempotente · [W] mundo abierto. Sin marcas: el servidor no las declaró y clasifico por nombre."

// PersonView is one agenda entry for the window.
type PersonView struct {
	Name      string    `json:"name"`
	Phone     string    `json:"phone"`
	Grants    []string  `json:"grants"`
	State     string    `json:"state"`
	Suspended bool      `json:"suspended"`
	Reason    string    `json:"reason,omitempty"`
	Live      bool      `json:"live"`
	Onboarded bool      `json:"onboarded"`
	Auth      string    `json:"auth"` // "", pending, active, expired
	Added     time.Time `json:"added"`
	GitHub    string    `json:"github,omitempty"`
	Avatar    string    `json:"avatar,omitempty"` // changes with the picture; "" when there is none
}

// ConnView is an MCP connection and whether it is cut.
type ConnView struct {
	Name   string   `json:"name"`
	Cut    bool     `json:"cut"`
	People []string `json:"people,omitempty"` // who may use it
	Type   string   `json:"type"`
	Target string   `json:"target"` // URL or command, never headers or env
	App    bool     `json:"app"`
}

// FolderOption is a folder the owner can share.
type FolderOption struct {
	Label string `json:"label"` // dev/corz
	Path  string `json:"path"`
}

// GrantOptions are the permissions the owner can give.
type GrantOptions struct {
	Folders []FolderOption   `json:"folders"`
	CLIs    []grants.CLIInfo `json:"clis"`
	Conns   []string         `json:"conns"`
	// GitHub organizations and Vercel teams the owner can share; the owner's
	// personal accounts go apart (GitHubMe, VercelMe: their names, "" if unknown).
	Orgs     []string            `json:"orgs"`
	Teams    []grants.VercelTeam `json:"teams"`
	GitHubMe string              `json:"github_me"`
	VercelMe string              `json:"vercel_me"`
}

// TeamView is the agenda and the connections, for the window.
type TeamView struct {
	Available   bool         `json:"available"`
	TOTP        bool         `json:"totp"`
	People      []PersonView `json:"people"`
	Connections []ConnView   `json:"connections"`
	Contacts    []PersonView `json:"contacts"` // contacts: in config.yaml, read-only
	Options     GrantOptions `json:"options"`
}

// Team reads the agenda and the connections.
func (b *Bridge) Team() (TeamView, error) {
	v := TeamView{Available: b.Delegates != nil, TOTP: b.verifier() != nil, People: []PersonView{}, Connections: []ConnView{}, Contacts: []PersonView{}}
	people, err := b.Store.People()
	if err != nil {
		return v, err
	}
	live := b.delegateSessions()
	usedBy := map[string][]string{}
	for _, p := range people {
		set := b.accessOf(p)
		raw, _ := b.Store.Grants(p.ID)
		auth, _ := b.Store.PersonAuth(p.ID)
		isLive := slices.Contains(live, p.Name)
		v.People = append(v.People, PersonView{Name: p.Name, Phone: displayPhone(p.Phone), Grants: append([]string{}, raw...), State: b.personState(p, set, isLive),
			Suspended: p.Suspended, Reason: p.Reason, Live: isLive, Onboarded: !p.Onboarded.IsZero(), Auth: auth.State, Added: p.Added, GitHub: p.GitHub, Avatar: b.avatarVersion(p)})
		for _, c := range set.Conns {
			usedBy[c] = append(usedBy[c], p.Name)
		}
	}
	for _, n := range b.cfg.ContactNames() {
		ph := b.cfg.Contacts[n]
		if !slices.ContainsFunc(people, func(p store.Person) bool { return p.Phone == canonical(ph) }) {
			v.Contacts = append(v.Contacts, PersonView{Name: n, Phone: displayPhone(ph)})
		}
	}
	for _, c := range b.cfg.ConnectionList() {
		target := c.URL
		if c.Type == "stdio" {
			target = strings.TrimSpace(c.Command + " " + strings.Join(c.Args, " "))
		}
		v.Connections = append(v.Connections, ConnView{Name: c.Name, Cut: b.isCut(c.Name), People: usedBy[c.Name],
			Type: c.Type, Target: target, App: b.cfg.FromApp(c.Name)})
		v.Options.Conns = append(v.Options.Conns, c.Name)
	}
	for _, dir := range b.cfg.FolderOptions() {
		v.Options.Folders = append(v.Options.Folders, FolderOption{Label: grants.Label(dir), Path: dir})
	}
	v.Options.CLIs = grants.CLIs
	o := b.grantsEnv().Owner
	v.Options.Orgs, v.Options.Teams = o.Orgs, o.SharedTeams()
	v.Options.GitHubMe, v.Options.VercelMe = o.GitHub, o.Vercel
	return v, nil
}

// VerifyCode checks the authenticator code for a window action that gives access
// (it counts toward the kill switch like any wrong code). Without an
// authenticator set up there is nothing to check.
func (b *Bridge) VerifyCode(code string) error {
	v := b.verifier()
	if v == nil {
		return nil
	}
	if !isCode(code) {
		return errors.New("esto da acceso: falta tu código de la app autenticadora")
	}
	if !v.Verify(code) {
		if v.Reused(code) {
			return errors.New("ese código ya se usó: espera el siguiente de tu app (cambia cada 30 s)")
		}
		msg := "❌ Código inválido."
		b.badCodeTo(func(s string) { msg = s })
		return errors.New(msg)
	}
	b.resetBadCodes()
	return nil
}

// SetGrants replaces someone's permissions. Before the onboarding nothing reaches
// them; after it, the change applies to their next tool call, so giving a new
// permission then needs the owner's code. Taking one away never does.
func (b *Bridge) SetGrants(name string, list []string, code string) error {
	p, err := b.Store.PersonByName(name)
	if err != nil {
		return err
	}
	var parsed []grants.Grant
	for _, s := range list {
		g, err := grants.Parse(s)
		if err != nil {
			return err
		}
		parsed = append(parsed, g)
	}
	parsed, _ = grants.Upgrade(parsed)
	var clean []string
	for _, g := range parsed {
		switch g.Kind {
		case grants.Files:
			i := slices.IndexFunc(b.cfg.FolderOptions(), func(f string) bool { return grants.SameDir(f, g.Target) })
			if i < 0 {
				return fmt.Errorf("la carpeta %q no está entre las que compartes (team_folders)", g.Target)
			}
			g.Target = b.cfg.FolderOptions()[i]
		case grants.MCP:
			if !b.knownConnection(g.Target) {
				return fmt.Errorf("no existe la conexión %q", g.Target)
			}
		}
		if !slices.Contains(clean, g.String()) {
			clean = append(clean, g.String())
		}
	}
	old, err := b.Store.Grants(p.ID)
	if err != nil {
		return err
	}
	adds := false
	for _, g := range clean {
		if !slices.Contains(old, g) {
			adds = true
		}
	}
	if adds && !p.Onboarded.IsZero() {
		if err := b.VerifyCode(code); err != nil {
			return codeErr{err}
		}
	}
	if err := b.Store.SetGrants(p.ID, clean); err != nil {
		return err
	}
	b.refreshDelegate(p.ID)
	b.Log.Info("permissions changed", "person", p.Name, "grants", strings.Join(clean, ","))
	if adds && !p.Onboarded.IsZero() {
		b.Alerts.Send("Permisos", fmt.Sprintf("%s: %s", p.Name, strings.Join(clean, ", ")), true)
	}
	return nil
}

// personPhone is the canonical form of a number typed for the agenda. A national
// number (10 digits) gets the owner's country code, as WhatsApp always sends one.
func (b *Bridge) personPhone(raw string) string {
	p := canonical(raw)
	owner := canonical(b.cfg.OwnerPhone)
	if len(p) == 10 && len(owner) > 10 && config.IsPhone(p) {
		p = canonical(owner[:len(owner)-10] + p)
	}
	return p
}

// fixPhones adds the country code to numbers saved without one, which never
// matched the person's messages.
func (b *Bridge) fixPhones() {
	people, err := b.Store.People()
	if err != nil {
		return
	}
	for _, p := range people {
		if fixed := b.personPhone(p.Phone); fixed != p.Phone {
			if _, err := b.Store.AddPerson(p.Name, fixed, p.Role); err != nil {
				b.Log.Warn("fix phone", "person", p.Name, "err", err)
				continue
			}
			b.Log.Info("phone fixed with the country code", "person", p.Name)
		}
	}
}

// migrateGrants turns folder permissions saved by project name (before folders
// could be shared) into the folder's path.
func (b *Bridge) migrateGrants() {
	people, err := b.Store.People()
	if err != nil {
		return
	}
	for _, p := range people {
		old, _ := b.Store.Grants(p.ID)
		changed := false
		var gs []grants.Grant
		for _, raw := range old {
			g, err := grants.Parse(raw)
			if err != nil {
				continue
			}
			if g.Kind == grants.Files && !filepath.IsAbs(g.Target) {
				if dir, ok := b.cfg.Projects[g.Target]; ok {
					g.Target, changed = filepath.Clean(dir), true
				}
			}
			gs = append(gs, g)
		}
		// cli:gh and cli:vercel became organizations and teams.
		gs, upgraded := grants.Upgrade(gs)
		changed = changed || upgraded
		next := make([]string, 0, len(gs))
		for _, g := range gs {
			next = append(next, g.String())
		}
		if changed {
			_ = b.Store.SetGrants(p.ID, next)
			b.Log.Info("folder permissions migrated", "person", p.Name, "grants", strings.Join(next, ","))
		}
	}
}

// ConnectionChanged ends the sessions that may use conn and, when idle, the
// owner's, so the next ones are built with the connection as it is now.
func (b *Bridge) ConnectionChanged(conn string) {
	b.stopDelegatesUsing(conn)
	b.mu.Lock()
	busy := b.busy
	b.mu.Unlock()
	if !busy {
		b.dropProc(false, "ok")
	}
}

// ConnectionRemoved takes a deleted connection out of everyone's permissions.
func (b *Bridge) ConnectionRemoved(conn string) {
	b.stopDelegatesUsing(conn)
	people, _ := b.Store.People()
	g := grants.Grant{Kind: grants.MCP, Target: conn}.String()
	for _, p := range people {
		old, _ := b.Store.Grants(p.ID)
		if slices.Contains(old, g) {
			_ = b.Store.SetGrants(p.ID, slices.DeleteFunc(old, func(x string) bool { return x == g }))
		}
	}
	b.ConnectionChanged(conn)
}

// codeErr is a missing or wrong authenticator code.
type codeErr struct{ error }

// SavePerson adds someone to the agenda or updates their number. It tells them
// nothing. Moving someone who already has access to another number gives that
// number access, so it needs the owner's code.
func (b *Bridge) SavePerson(name, phone, code string) (store.Person, error) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" || len(name) > 40 || strings.HasPrefix(name, "/") {
		return store.Person{}, errors.New("escribe un nombre (hasta 40 letras)")
	}
	if isCode(name) || looksLikePhone(name) {
		return store.Person{}, errors.New("el nombre no puede ser un número")
	}
	phone = b.personPhone(phone)
	if !config.IsPhone(phone) || len(phone) < 11 {
		return store.Person{}, errors.New("ese número no parece válido: usa lada de país (ej. +52 1 55 1234 5678)")
	}
	if phone == canonical(b.cfg.OwnerPhone) {
		return store.Person{}, errors.New("ese es tu número: tú ya tienes acceso completo")
	}
	old, err := b.Store.PersonByName(name)
	exists := err == nil
	moved := exists && old.Phone != phone
	if moved && b.canUseMark(old) {
		if err := b.VerifyCode(code); err != nil {
			return store.Person{}, codeErr{err}
		}
	}
	p, err := b.Store.AddPerson(name, phone, "")
	if err != nil {
		if strings.Contains(err.Error(), "already belongs") {
			return store.Person{}, errors.New("ese número ya es de otra persona en la agenda")
		}
		return store.Person{}, err
	}
	if moved {
		b.stopDelegate(old.ID, "killed")
	}
	if !exists || moved {
		b.contactsChanged()
		_ = b.Store.Set(avatarKey(p.ID), "")
		go b.refreshAvatar(p)
	}
	return p, nil
}

// knownContacts lists everyone Mark can write to by name: config.yaml contacts and
// the agenda.
func (b *Bridge) knownContacts() []string {
	names := b.cfg.ContactNames()
	if people, err := b.Store.People(); err == nil {
		for _, p := range people {
			if !slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, p.Name) }) {
				names = append(names, p.Name)
			}
		}
	}
	slices.SortFunc(names, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	return names
}

// contactsChanged restarts the owner's session when idle, so its prompt lists the
// agenda as it is now (the conversation resumes; nothing is lost).
func (b *Bridge) contactsChanged() {
	b.mu.Lock()
	busy := b.busy
	b.mu.Unlock()
	if !busy {
		b.dropProc(false, "ok")
	}
}

func looksLikePhone(s string) bool {
	return strings.Trim(s, "+0123456789-() ") == "" && strings.ContainsAny(s, "0123456789")
}

func personErr(err error, usage string) string {
	if _, ok := err.(codeErr); ok {
		return err.Error() + "\n" + usage
	}
	return "⚠️ " + err.Error()
}

// githubLogins tells the owner's session who is who on GitHub, so "Sam's PR"
// finds its author.
func (b *Bridge) githubLogins() string {
	people, err := b.Store.People()
	if err != nil {
		return ""
	}
	var parts []string
	for _, p := range people {
		if p.GitHub != "" {
			parts = append(parts, p.Name+" = "+p.GitHub)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "GitHub logins of people in the agenda (to find their PRs: --author LOGIN): " + strings.Join(parts, ", ") + ".\n"
}

// SetGitHub saves someone's GitHub login (no code needed: it opens nothing).
func (b *Bridge) SetGitHub(name, login string) error {
	login = strings.TrimPrefix(strings.TrimSpace(login), "@")
	if login != "" && !githubLogin.MatchString(login) {
		return fmt.Errorf("%q no parece un usuario de GitHub", login)
	}
	p, err := b.Store.PersonByName(name)
	if err != nil {
		return err
	}
	if p.GitHub == login {
		return nil
	}
	if login != "" {
		// Catch typos; if GitHub can't be reached, keep it anyway.
		if _, err := b.githubID(login); errors.Is(err, errNoGitHubUser) {
			return fmt.Errorf("%q no existe en GitHub", login)
		}
	}
	if err := b.Store.SetGitHub(p.ID, login); err != nil {
		return err
	}
	_ = os.Remove(b.githubAvatar(p.ID)) // the next one is theirs
	b.refreshDelegate(p.ID)
	b.contactsChanged()
	return nil
}

var githubLogin = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)
