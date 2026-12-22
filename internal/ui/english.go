package ui

import (
	"regexp"
	"strings"

	"mark/internal/bridge"
)

// The window speaks English; WhatsApp speaks the owner's Spanish. What the
// bridge says goes to both, so its messages are put in English here, on their
// way to the window. Anything unknown passes through as it came.

// english translates a bridge message, whole or line by line.
func english(s string) string {
	switch {
	case s == "" || strings.HasPrefix(s, "```"): // a terminal's screen is not ours to touch
		return s
	case strings.HasPrefix(s, "*Comandos*\n"):
		return helpEN
	case strings.HasPrefix(s, "*Agenda* (las personas"):
		return agendaHelpEN
	}
	if t, ok := phrase(s); ok {
		return t
	}
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = line(l)
	}
	return strings.Join(lines, "\n")
}

func line(l string) string {
	if t, ok := phrase(l); ok {
		return t
	}
	// Facts in a row ("a · b"), then lists ("a, b"): each on its own.
	for _, sep := range []string{" · ", ", "} {
		if strings.Contains(l, sep) {
			parts := strings.Split(l, sep)
			for i, p := range parts {
				parts[i] = line(p)
			}
			return strings.Join(parts, ", ")
		}
	}
	return l
}

// phrase translates s when it is one of the known messages; what fills its
// blanks (an error, a state) is translated too.
func phrase(s string) (string, bool) {
	for _, p := range phrases {
		m := p.es.FindStringSubmatch(s)
		if m == nil {
			continue
		}
		out := p.en
		for _, v := range m[1:] {
			out = strings.Replace(out, "%s", strings.ReplaceAll(english(v), "%s", "%\x00s"), 1)
		}
		return strings.ReplaceAll(out, "%\x00s", "%s"), true
	}
	return "", false
}

type pair struct {
	es *regexp.Regexp
	en string
}

var phrases = compile(messages)

func compile(list [][2]string) []pair {
	out := make([]pair, 0, len(list))
	for _, m := range list {
		re := strings.ReplaceAll(regexp.QuoteMeta(m[0]), "%s", "(.+?)")
		out = append(out, pair{regexp.MustCompile("(?s)^" + re + "$"), m[1]})
	}
	return out
}

// snapshotEN puts what waits for the owner in English (what Claude asks stays as asked).
func snapshotEN(s bridge.Snapshot) bridge.Snapshot {
	for i := range s.Pending {
		p := &s.Pending[i]
		if t, ok := phrase(p.Reason); ok {
			p.Reason = t
		}
		if rest, ok := strings.CutPrefix(p.Detail, "Mensaje para "); ok {
			p.Detail = "Message to " + rest
		}
	}
	return s
}

func teamEN(v bridge.TeamView) bridge.TeamView {
	for _, list := range [][]bridge.PersonView{v.People, v.Contacts} {
		for i := range list {
			list[i].State = english(list[i].State)
			list[i].Phone = english(list[i].Phone)
		}
	}
	return v
}

const helpEN = "*Commands*\n" +
	"`/status` state, account, project, use and what is pending\n" +
	"`/stop` cancels the current task (the session stays)\n" +
	"`/kill` ends everything and stops Mark\n" +
	"`/start [code]` resumes after /kill\n" +
	"`/clear` clears Claude's session (cuts what it is doing; keeps who Mark is and your config)\n" +
	"`/new` starts a new session (waits for the task to finish)\n" +
	"`/totp CODE` activates the authenticator app (after mark totp-setup)\n" +
	"`/secret NAME VALUE` stores an encrypted secret\n" +
	"`/secrets` lists the stored secrets\n" +
	"`/account [name]` shows or switches the Claude account\n" +
	"`/project [name]` shows or switches the project\n" +
	"`/agenda` the people who can ask Mark for things (`/agenda help`)\n" +
	"`/suspend NAME|all`, `/resume NAME`, `/cut CONNECTION`, `/catalog`\n" +
	"`/term [N|off]` lists the window's terminals, follows one on WhatsApp or lets it go\n" +
	"`/k KEYS` presses keys in the followed terminal, `/screen [N]` shows it\n" +
	"`/restart` restarts Mark (your terminals go on)\n" +
	"`/help` this help"

const agendaHelpEN = "*Agenda* (the people Mark knows)\n" +
	"`/agenda` lists contacts, permissions and state\n" +
	"`/agenda add NAME NUMBER` Mark knows them and can write to them (they aren't told)\n" +
	"`/agenda rm NAME`\n" +
	"Permissions and the onboarding are given from the Agenda view.\n" +
	"`/suspend NAME|all` cuts their access at once\n" +
	"`/resume NAME|all [code]` gives it back\n" +
	"`/cut CONNECTION` turns a connection off for everyone (you included)\n" +
	"`/uncut CONNECTION [code]`\n" +
	"`/catalog [CONNECTION]` what each tool does (with a connection, reads it again)\n" +
	"`/env` and your pasted .env: Mark keeps the values and Claude only sees the names; tell it which project they go to"

// messages pairs each Spanish message with its English one; %s are the blanks,
// in the same order on both sides. The specific ones go before the general.
var messages = [][2]string{
	// tasks and session
	{"⏹️ Cancelado. La sesión sigue; el próximo mensaje la retoma.", "⏹️ Cancelled. The session stays; the next message picks it up."},
	{"No hay nada en curso.", "There is nothing running."},
	{"🔄 Me reinicio en cuanto termine lo que está en curso. Tus terminales siguen abiertas.", "🔄 I restart as soon as what is running ends. Your terminals stay open."},
	{"⚠️ No puedo reiniciarme: %s", "⚠️ I can't restart: %s"},
	{"⚠️ No pude reiniciarme: %s", "⚠️ I could not restart: %s"},
	{"✅ Ya reinicié, con los cambios puestos.", "✅ Restarted, with the changes in."},
	{"reemplaza a Mark", "replaces Mark"},
	{"cambia la configuración de Mark", "changes Mark's settings"},
	{"decide a quién obedezco o qué puedo hacer", "decides who I obey or what I may do"},
	{"🧹 Sesión limpia. El próximo mensaje empieza desde cero, con las mismas indicaciones y configuración.", "🧹 Session cleared. The next message starts over, with the same instructions and settings."},
	{"🧹 Corté la tarea en curso y limpié la sesión. El próximo mensaje empieza desde cero, con las mismas indicaciones y configuración.", "🧹 Stopped the running task and cleared the session. The next message starts over, with the same instructions and settings."},
	{"🆕 Sesión nueva. El próximo mensaje empieza desde cero.", "🆕 New session. The next message starts over."},
	{"Hay una tarea en curso. Espera a que termine o envía /stop.", "There is a task running. Wait for it to finish or send /stop."},
	{"Ya estaba activo.", "It was already active."},
	{"🟢 Reanudado.", "🟢 Resumed."},
	{"Para reanudar envía /start con tu código de la app autenticadora (ej. /start 123456).", "To resume, send /start with your authenticator code (e.g. /start 123456)."},
	{"No conozco %s. Envía /help.", "I don't know %s. Send /help."},
	{"Los comandos empiezan con /.", "Commands start with /."},
	{"Le pasé a tu sesión los nombres de las variables; los valores se quedan con Mark.", "I gave your session the names of the variables; Mark keeps the values."},

	// secrets and authenticator
	{"Los secretos no están disponibles.", "Secrets are not available."},
	{"No hay secretos guardados.", "There are no stored secrets."},
	{"Uso: /secret NOMBRE VALOR", "Usage: /secret NAME VALUE"},
	{"🔑 Guardé *%s* cifrado. Borra tu mensaje del chat (Eliminar para todos).", "🔑 Stored *%s* encrypted."},
	{"La app autenticadora ya está activa.", "The authenticator app is already active."},
	{"No hay una app autenticadora por activar. En la PC ejecuta `mark totp-setup`.", "There is no authenticator app to activate. On the PC, run `mark totp-setup`."},
	{"❌ Código inválido. Envía /totp seguido del código actual de tu app.", "❌ Wrong code. Send /totp followed by your app's current code."},
	{"⚠️ No pude guardar la llave: %s", "⚠️ Could not store the key: %s"},
	{"✅ App autenticadora activada. Las acciones críticas y /start te pedirán el código.", "✅ Authenticator app activated. Critical actions and /start will ask for the code."},
	{"esto da acceso: falta tu código de la app autenticadora", "this gives access: your authenticator code is missing"},
	{"ese código ya se usó: espera el siguiente de tu app (cambia cada 30 s)", "that code was already used: wait for your app's next one (it changes every 30 s)"},
	{"Ese código ya se usó: espera el siguiente de tu app (cambia cada 30 s).", "That code was already used: wait for your app's next one (it changes every 30 s)."},
	{"Esto da acceso: agrega tu código de la app autenticadora al final.", "This gives access: add your authenticator code at the end."},
	{"❌ Código inválido (%s).", "❌ Wrong code (%s)."},
	{"❌ Código inválido.", "❌ Wrong code."},

	// account and project
	{"*Cuentas*", "*Accounts*"},
	{"*Proyectos*", "*Projects*"},
	{"No existe la cuenta %s. Opciones: %s", "There is no account %s. Options: %s"},
	{"No existe la proyecto %s. Opciones: %s", "There is no project %s. Options: %s"},
	{"Ya estás en la cuenta *%s*.", "You are already on the account *%s*."},
	{"Ya estás en la proyecto *%s*.", "You are already in the project *%s*."},
	{"✅ cuenta: *%s* (%s)", "✅ Account: *%s* (%s)"},
	{"✅ proyecto: *%s* (%s)", "✅ Project: *%s* (%s)"},
	{"sesión nueva", "new session"},
	{"retomo la sesión anterior", "picking up the last session"},

	// status
	{"🔴 Detenido (/kill)", "🔴 Stopped (/kill)"},
	{"🟢 Activo", "🟢 Active"},
	{"Claude: trabajando hace %s", "Claude: working for %s"},
	{"Claude: en espera (sesión abierta)", "Claude: idle (session open)"},
	{"Claude: sin proceso", "Claude: not running"},
	{"Aprobaciones pendientes: %s", "Pending approvals: %s"},
	{"Preguntas pendientes: %s", "Pending questions: %s"},
	{"Cuenta: %s", "Account: %s"},
	{"Proyecto: %s", "Project: %s"},
	{"Sesión: nueva", "Session: new"},
	{"Sesión: %s", "Session: %s"},
	{"App autenticadora: configurada · Alertas: %s", "Authenticator app: set up\nAlerts: %s"},
	{"App autenticadora: NO configurada · Alertas: %s", "Authenticator app: NOT set up\nAlerts: %s"},
	{"solo log", "log only"},
	{"Agenda: %s personas (%s activas) · en sesión: %s", "Agenda: %s people (%s active), in session: %s"},
	{"Agenda: %s personas (%s activas)", "Agenda: %s people (%s active)"},
	{"✂️ Cortadas: %s", "✂️ Cut: %s"},
	{"Encendido hace %s", "Up for %s"},

	// agenda
	{"La agenda no está disponible en esta instalación.", "The agenda is not available in this installation."},
	{"Uso: /agenda add NOMBRE NÚMERO", "Usage: /agenda add NAME NUMBER"},
	{"Mark lo reconoce y puede escribirle si se lo pides; no le avisa nada. Los permisos se dan desde la ventana.", "Mark knows them and can write to them if you ask; they aren't told. Permissions are given from the Agenda view."},
	{"📇 *%s* (%s) está en la agenda: Mark lo conoce y puede escribirle. No le avisé nada.", "📇 *%s* (%s) is in the agenda: Mark knows them and can write to them. I haven't told them anything."},
	{"Uso: /agenda rm NOMBRE", "Usage: /agenda rm NAME"},
	{"🗑️ Quité a *%s* de la agenda. Sus mensajes vuelven a llegarte como de cualquier contacto.", "🗑️ Removed *%s* from the agenda. Their messages reach you like any contact's again."},
	{"No hay nadie llamado %s en la agenda. Envía /agenda para ver la lista.", "There is no one called %s in the agenda. Send /agenda to see the list."},
	{"Nadie todavía. Agrega con /agenda add NOMBRE NÚMERO.", "Nobody yet. Add someone with /agenda add NAME NUMBER."},
	{"✂️ Conexiones cortadas: %s", "✂️ Cut connections: %s"},
	{"/agenda help para ver los comandos.", "/agenda help shows the commands."},
	{"suspendido (suspendido por ti)", "suspended (by you)"},
	{"suspendido (%s)", "suspended (%s)"},
	{"suspendido", "suspended"},
	{"contacto", "contact"},
	{"permisos sin enviar", "permissions not sent"},
	{"en sesión", "in session"},
	{"activo, autenticador sin activar", "active, authenticator not activated"},
	{"activo, QR vencido", "active, QR expired"},
	{"activo", "active"},
	{"sin permisos", "no permissions"},
	{"sin número", "no number"},
	{"automático: %s", "automatic: %s"},
	{"%s intentos bloqueados en %s", "%s blocked attempts in %s"},
	{"más de %s cambios en una hora", "more than %s changes in an hour"},
	{"%s códigos incorrectos", "%s wrong codes"},
	{"Carpeta %s (leer y editar)", "Folder %s (read and edit)"},
	{"Conexión %s", "Connection %s"},
	{"%s: todos los equipos de %s", "%s: all of %s's teams"},
	{"%s: todas las organizaciones de %s", "%s: all of %s's organizations"},
	{"%s: la cuenta personal de %s", "%s: %s's personal account"},
	{"la cuenta personal de %s", "%s's personal account"},
	{"escribe un nombre (hasta 40 letras)", "type a name (up to 40 letters)"},
	{"el nombre no puede ser un número", "the name can't be a number"},
	{"ese número no parece válido: usa lada de país (ej. +52 1 55 1234 5678)", "that number doesn't look right: use the country code (e.g. +52 1 55 1234 5678)"},
	{"ese es tu número: tú ya tienes acceso completo", "that is your own number: you already have full access"},
	{"ese número ya es de otra persona en la agenda", "that number already belongs to someone else in the agenda"},
	{"%s no parece un usuario de GitHub", "%s doesn't look like a GitHub username"},
	{"%s no existe en GitHub", "%s doesn't exist on GitHub"},
	{"la carpeta %s no está entre las que compartes (team_folders)", "the folder %s is not among the ones you share (team_folders)"},
	{"no existe la conexión %s", "there is no connection %s"},
	{"permiso inválido %s", "invalid permission %s"},
	{"cuenta inválida %s", "invalid account %s"},
	{"no conozco el CLI %s", "unknown CLI %s"},

	// access
	{"Uso: /suspend NOMBRE o /suspend todos", "Usage: /suspend NAME or /suspend all"},
	{"🔴 Suspendí a todos (%s) y detuve %s sesiones. Solo tú le das órdenes a Mark.", "🔴 Suspended everyone (%s); sessions stopped: %s. Only you give Mark orders."},
	{"🔴 *%s* suspendido. Sus mensajes te llegan como de cualquier contacto.", "🔴 *%s* suspended. Their messages reach you like any contact's."},
	{"Uso: /resume NOMBRE|todos [código]", "Usage: /resume NAME|all [code]"},
	{"🟢 Reactivé a %s con sus mismos permisos. %s siguen suspendidos porque Mark los cortó solo: reactívalos uno por uno.", "🟢 People reactivated with the same permissions: %s. Still suspended because Mark cut them off by itself: %s. Reactivate those one by one."},
	{"🟢 Reactivé a %s con sus mismos permisos.", "🟢 People reactivated with the same permissions: %s."},
	{"🟢 *%s* reactivado con sus mismos permisos.", "🟢 *%s* reactivated with the same permissions."},
	{"Uso: /cut CONEXIÓN. Conexiones: %s", "Usage: /cut CONNECTION. Connections: %s"},
	{"Uso: /cut CONEXIÓN. Conexiones: ", "Usage: /cut CONNECTION. There are no connections."},
	{"No conozco la conexión %s. Conexiones: %s", "I don't know the connection %s. Connections: %s"},
	{"No conozco la conexión %s. Conexiones: ", "I don't know the connection %s. There are none."},
	{"No conozco la conexión %s.", "I don't know the connection %s."},
	{"✂️ Corté *%s* para todos. Detuve %s sesiones del equipo y tu tarea en curso.", "✂️ Cut *%s* for everyone. Team sessions stopped: %s, and your running task."},
	{"✂️ Corté *%s* para todos. Detuve %s sesiones del equipo.", "✂️ Cut *%s* for everyone. Team sessions stopped: %s."},
	{"Ojo: esto apaga la conexión en Mark. Si sospechas que el token se filtró, revócalo también en el servicio.", "Note: this turns the connection off in Mark. If you think the token leaked, revoke it in the service too."},
	{"Uso: /uncut CONEXIÓN [código]", "Usage: /uncut CONNECTION [code]"},
	{"*%s* no estaba cortada.", "*%s* was not cut."},
	{"🔌 *%s* vuelve a estar disponible.", "🔌 *%s* is available again."},

	// onboarding
	{"dale al menos un permiso antes de mandarle el onboarding", "give them at least one permission before sending the onboarding"},
	{"no puedo mandar el QR del autenticador desde esta instalación", "this installation can't send the authenticator QR"},
	{"mandé la presentación, pero no el QR: %s", "sent the introduction, but not the QR: %s"},
	{"Le mandé el onboarding a *%s* con un autenticador nuevo. El QR se borra del chat al activarlo, o en 24 h.", "Sent the onboarding to *%s* with a new authenticator. The QR is deleted from the chat once activated, or after 24 h."},
	{"Le mandé el onboarding a *%s*; su autenticador sigue igual.", "Sent the onboarding to *%s*; their authenticator stays the same."},

	// catalog
	{"El catálogo no está disponible.", "The catalog is not available."},
	{"Nadie de la agenda usa conexiones todavía. Para ver una: /catalog CONEXIÓN.", "No one in the agenda uses connections yet. To see one: /catalog CONNECTION."},
	{"[R] solo lectura · [D] destructiva · [I] idempotente · [W] mundo abierto. Sin marcas: el servidor no las declaró y clasifico por nombre.", "[R] read-only, [D] destructive, [I] idempotent, [W] open world. No marks: the server declared none, so Mark goes by the name."},
	{"✂️ cortada", "✂️ cut"},
	{"sin catálogo todavía (clasifico por nombre)", "no catalog yet (Mark goes by the name)"},
	{"sin herramientas conocidas", "no known tools"},
	{"%s herramientas, %s con anotaciones", "%s tools, %s annotated"},
	{"lectura (%s): %s", "read (%s): %s"},
	{"escritura (%s): %s", "write (%s): %s"},
	{"críticas (%s): %s", "critical (%s): %s"},

	// terminals
	{"Las terminales no están disponibles.", "Terminals are not available."},
	{"No hay terminales abiertas en la ventana de Mark.", "There are no open terminals."},
	{"📟 *Terminales abiertas*", "📟 *Open terminals*"},
	{"/term N para seguir una desde aquí · /term off para soltarla", "/term N follows one on WhatsApp, /term off lets it go"},
	{"🖥️ Solté la terminal %s. Lo que escribas vuelve a Mark.", "🖥️ Let go of terminal %s. What you write on WhatsApp goes to Mark again."},
	{"No estabas siguiendo ninguna terminal.", "There is no followed terminal."},
	{"📟 Sigo la terminal %s.", "📟 Following terminal %s."},
	{"Lo que escribas aquí le llega a Claude, y te paso lo que responda y lo que pida aprobar.", "What you write on WhatsApp goes to Claude; its answers and approvals come back there."},
	{"Lo que escribas aquí le llega a la shell, y te paso la salida de cada comando.", "What you write on WhatsApp goes to the shell; each command's output comes back there."},
	{"/k TECLAS para menús (/k 1, /k esc) · /pantalla para ver la terminal · /term off para soltarla", "/k KEYS for menus (/k 1, /k esc), /screen to see the terminal, /term off to let it go"},
	{"No sigues ninguna terminal. /term para ver cuáles hay.", "There is no followed terminal. /term lists them."},
	{"No sigues ninguna terminal. /pantalla N muestra la N; /term lista las abiertas.", "There is no followed terminal. /screen N shows terminal N; /term lists the open ones."},
	{"Ejemplos: /k 1 · /k enter · /k esc · /k up up enter · /k ctrl+c", "Examples: /k 1, /k enter, /k esc, /k up up enter, /k ctrl+c"},
	{"No hay una terminal %s abierta. /term lista las que hay.", "There is no open terminal %s. /term lists them."},
	{"La terminal %s ya terminó.", "Terminal %s has ended."},
	{"No hay esa terminal. /term lista las abiertas.", "There is no such terminal. /term lists the open ones."},
	{"sin teclas", "no keys"},
	{"(la terminal está en blanco)", "(the terminal is blank)"},
	{"trabajando ← la sigues", "working (followed)"},
	{"esperando ← la sigues", "waiting (followed)"},
	{"trabajando", "working"},
	{"esperando", "waiting"},
	{"terminada", "ended"},

	// why an approval is needed
	{"comando destructivo o a producción", "destructive command, or one to production"},
	{"SQL que modifica la base", "SQL that changes the database"},
	{"operación de Supabase", "Supabase operation"},
	{"envía un correo", "sends an email"}, {"publica cambios", "publishes changes"}, {"borra recursos", "deletes resources"}, {"escribe a otra persona", "writes to someone else"},
	{"el comando toca una carpeta personal", "the command touches a personal folder"},

	{"Uso: %s", "Use: %s"},
	{"⚠️ %s", "⚠️ %s"},
}
