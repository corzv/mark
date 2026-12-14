package bridge

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"mark/internal/catalog"
	"mark/internal/config"
	"mark/internal/pending"
	"mark/internal/store"
)

func canonical(p string) string { return config.CanonicalPhone(p) }

const agendaHelp = `*Agenda* (personas que pueden pedirle cosas a Mark)
/agenda · lista personas, roles y estado
/agenda add NOMBRE NÚMERO ROL [código]
/agenda rol NOMBRE ROL [código]
/agenda rm NOMBRE
/suspend NOMBRE|todos · corta su acceso al instante
/resume NOMBRE [código]
/cut CONEXIÓN · apaga una conexión para todos (tú incluido)
/uncut CONEXIÓN [código]
/catalog [CONEXIÓN] · qué hace cada herramienta (con conexión: la vuelve a leer)`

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
		const usage = "Uso: /agenda add NOMBRE NÚMERO ROL [código]"
		rest, ok := b.requireCode(say, rest, usage)
		if !ok {
			return
		}
		if len(rest) < 3 {
			say(usage)
			return
		}
		// The number may come with spaces (+52 1 55 1234 5678): everything between name and role.
		name, role := rest[0], strings.ToLower(rest[len(rest)-1])
		phone := canonical(strings.Join(rest[1:len(rest)-1], ""))
		if !config.IsPhone(phone) {
			say("Ese número no parece válido: usa lada de país, solo dígitos (ej. 5215512345678).")
			return
		}
		if phone == canonical(b.cfg.OwnerPhone) {
			say("Ese es tu número: tú ya tienes acceso completo.")
			return
		}
		if b.cfg.Role(role) == nil {
			say(fmt.Sprintf("No existe el rol %q. Roles en la config: %s", role, rolesOr(b.cfg.RoleNames())))
			return
		}
		p, err := b.Store.AddPerson(name, phone, role)
		if err != nil {
			say("⚠️ " + err.Error())
			return
		}
		b.Alerts.Send("Agenda", fmt.Sprintf("%s agregado con rol %s.", p.Name, p.Role), true)
		say(fmt.Sprintf("✅ *%s* (%s) con rol *%s*. Ya puede escribirle a Mark.", p.Name, displayPhone(p.Phone), p.Role))
	case "rol", "role":
		const usage = "Uso: /agenda rol NOMBRE ROL [código]"
		rest, ok := b.requireCode(say, rest, usage)
		if !ok {
			return
		}
		if len(rest) != 2 {
			say(usage)
			return
		}
		role := strings.ToLower(rest[1])
		if b.cfg.Role(role) == nil {
			say(fmt.Sprintf("No existe el rol %q. Roles en la config: %s", role, rolesOr(b.cfg.RoleNames())))
			return
		}
		p, err := b.Store.PersonByName(rest[0])
		if err == nil {
			err = b.Store.SetRole(p.Name, role)
		}
		if err != nil {
			say(agendaErr(err, rest[0]))
			return
		}
		b.stopDelegate(p.ID, "killed") // the next message starts a session with the new role
		b.Alerts.Send("Agenda", fmt.Sprintf("%s ahora tiene rol %s.", p.Name, role), true)
		say(fmt.Sprintf("✅ *%s* ahora tiene rol *%s*.", p.Name, role))
	case "rm", "remove", "quita", "baja":
		if len(rest) != 1 {
			say("Uso: /agenda rm NOMBRE")
			return
		}
		p, err := b.Store.PersonByName(rest[0])
		if err == nil {
			err = b.Store.RemovePerson(p.Name)
		}
		if err != nil {
			say(agendaErr(err, rest[0]))
			return
		}
		b.stopDelegate(p.ID, "killed")
		_ = b.Store.Delete(delegateKey(p.ID))
		say(fmt.Sprintf("🗑️ Quité a *%s* de la agenda. Sus mensajes vuelven a llegarte como de cualquier contacto.", p.Name))
	default:
		say(agendaHelp)
	}
}

func agendaErr(err error, name string) string {
	if errors.Is(err, store.ErrNoPerson) {
		return fmt.Sprintf("No hay nadie llamado %q en la agenda. Envía /agenda para ver la lista.", name)
	}
	return "⚠️ " + err.Error()
}

func rolesOr(names []string) string {
	if len(names) == 0 {
		return "ninguno (define roles: en config.yaml)"
	}
	return strings.Join(names, ", ")
}

func (b *Bridge) agendaText() string {
	people, err := b.Store.People()
	if err != nil {
		return "⚠️ " + err.Error()
	}
	var sb strings.Builder
	sb.WriteString("*Agenda*\n")
	if len(people) == 0 {
		sb.WriteString("Nadie todavía. Agrega con /agenda add NOMBRE NÚMERO ROL.\n")
	}
	live := b.delegateSessions()
	for _, p := range people {
		state := "activo"
		switch {
		case p.Suspended && p.Reason != "":
			state = "suspendido (" + p.Reason + ")"
		case p.Suspended:
			state = "suspendido"
		case slices.Contains(live, p.Name):
			state = "en sesión"
		}
		if b.cfg.Role(p.Role) == nil {
			state += ", rol inexistente"
		}
		fmt.Fprintf(&sb, "%s *%s* · %s · %s · %s\n", ledFor(p), p.Name, displayPhone(p.Phone), p.Role, state)
	}
	if names := b.cfg.RoleNames(); len(names) > 0 {
		sb.WriteString("\n*Roles*\n")
		for _, n := range names {
			r := b.cfg.Role(n)
			fmt.Fprintf(&sb, "*%s* · %s · lectura %s, escritura %s, críticas %s\n", n, strings.Join(r.Connections, ", "), r.Read, r.Write, r.Critical)
		}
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

func (b *Bridge) suspendCommand(say func(string), args []string) {
	if b.Delegates == nil || len(args) != 1 {
		say("Uso: /suspend NOMBRE o /suspend todos")
		return
	}
	if strings.EqualFold(args[0], "todos") || strings.EqualFold(args[0], "all") {
		n, err := b.Store.SuspendAll("suspendido por ti")
		if err != nil {
			say("⚠️ " + err.Error())
			return
		}
		stopped := b.stopAllDelegates("killed")
		b.pending.RejectWhere("acceso suspendido", func(it *pending.Item) bool { return it.Person != "" })
		b.Alerts.Send("Agenda suspendida", fmt.Sprintf("%d personas suspendidas, %d sesiones detenidas.", n, stopped), true)
		say(fmt.Sprintf("🔴 Suspendí a todos (%d) y detuve %d sesiones. Solo tú le das órdenes a Mark.", n, stopped))
		return
	}
	p, err := b.Store.PersonByName(args[0])
	if err == nil {
		err = b.Store.Suspend(p.Name, "suspendido por ti")
	}
	if err != nil {
		say(agendaErr(err, args[0]))
		return
	}
	b.stopDelegate(p.ID, "killed")
	b.Alerts.Send("Persona suspendida", p.Name+" (por ti).", true)
	say(fmt.Sprintf("🔴 *%s* suspendido. Sus mensajes te llegan como de cualquier contacto.", p.Name))
}

func (b *Bridge) resumeCommand(say func(string), args []string) {
	const usage = "Uso: /resume NOMBRE [código]"
	args, ok := b.requireCode(say, args, usage)
	if !ok {
		return
	}
	if b.Delegates == nil || len(args) != 1 {
		say(usage)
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
	say(fmt.Sprintf("🟢 *%s* reactivado con rol *%s*.", p.Name, p.Role))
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
	// Without a name: the connections some role uses.
	var used []string
	for _, n := range b.cfg.RoleNames() {
		for _, c := range b.cfg.Role(n).Connections {
			if !slices.Contains(used, c) {
				used = append(used, c)
			}
		}
	}
	if len(used) == 0 {
		say("Ningún rol usa conexiones todavía. Para ver una: /catalog CONEXIÓN.")
		return
	}
	slices.Sort(used)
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
	Role      string    `json:"role"`
	Suspended bool      `json:"suspended"`
	Reason    string    `json:"reason,omitempty"`
	Live      bool      `json:"live"`
	NoRole    bool      `json:"noRole,omitempty"`
	Added     time.Time `json:"added"`
}

// RoleView is one role from the config, for the window.
type RoleView struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Connections []string `json:"connections"`
	Read        string   `json:"read"`
	Write       string   `json:"write"`
	Critical    string   `json:"critical"`
	PerHour     int      `json:"perHour"`
	Overrides   int      `json:"overrides"`
	App         bool     `json:"app"` // made in the window, editable there
}

// ConnView is an MCP connection and whether it is cut.
type ConnView struct {
	Name   string   `json:"name"`
	Cut    bool     `json:"cut"`
	Roles  []string `json:"roles,omitempty"`
	Type   string   `json:"type"`
	Target string   `json:"target"` // URL or command, never headers or env
	App    bool     `json:"app"`
}

// TeamView is the agenda, roles and cuts, for the window.
type TeamView struct {
	Available   bool         `json:"available"`
	TOTP        bool         `json:"totp"`
	People      []PersonView `json:"people"`
	Roles       []RoleView   `json:"roles"`
	Connections []ConnView   `json:"connections"`
}

// Team reads the agenda, roles and cuts.
func (b *Bridge) Team() (TeamView, error) {
	v := TeamView{Available: b.Delegates != nil, TOTP: b.verifier() != nil, People: []PersonView{}, Roles: []RoleView{}, Connections: []ConnView{}}
	people, err := b.Store.People()
	if err != nil {
		return v, err
	}
	live := b.delegateSessions()
	for _, p := range people {
		v.People = append(v.People, PersonView{Name: p.Name, Phone: displayPhone(p.Phone), Role: p.Role, Suspended: p.Suspended,
			Reason: p.Reason, Live: slices.Contains(live, p.Name), NoRole: b.cfg.Role(p.Role) == nil, Added: p.Added})
	}
	usedBy := map[string][]string{}
	for _, n := range b.cfg.RoleNames() {
		r := b.cfg.Role(n)
		v.Roles = append(v.Roles, RoleView{Name: n, Description: r.Description, Connections: r.Connections,
			Read: string(r.Read), Write: string(r.Write), Critical: string(r.Critical), PerHour: r.MaxActionsPerHour, Overrides: len(r.Tools),
			App: b.cfg.FromApp("role", n)})
		for _, c := range r.Connections {
			usedBy[c] = append(usedBy[c], n)
		}
	}
	for _, c := range b.cfg.ConnectionList() {
		target := c.URL
		if c.Type == "stdio" {
			target = strings.TrimSpace(c.Command + " " + strings.Join(c.Args, " "))
		}
		v.Connections = append(v.Connections, ConnView{Name: c.Name, Cut: b.isCut(c.Name), Roles: usedBy[c.Name],
			Type: c.Type, Target: target, App: b.cfg.FromApp("connection", c.Name)})
	}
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
		msg := "❌ Código inválido."
		b.badCodeTo(func(s string) { msg = s })
		return errors.New(msg)
	}
	b.resetBadCodes()
	return nil
}

// RoleChanged ends the sessions of people with that role: their next message
// starts one with the new rules.
func (b *Bridge) RoleChanged(role string) int {
	b.dmu.Lock()
	var hit []*dsession
	for id, s := range b.dsess {
		if s.person.Role == role {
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
