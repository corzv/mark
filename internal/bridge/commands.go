package bridge

import (
	"fmt"
	"math"
	"os"
	"strings"
	"time"

	"mark/internal/totp"

	"mark/internal/pending"
)

const helpText = `*Comandos*
/status · estado, cuenta, proyecto, uso y pendientes
/stop · cancela la tarea actual (la sesión se conserva)
/kill · mata todo y detiene a Mark
/start [código] · reanuda después de /kill
/clear · limpia la sesión de Claude (corta lo que esté haciendo; conserva quién es Mark y tu config)
/new · empieza una sesión nueva (espera a que termine la tarea)
/totp CÓDIGO · activa la app autenticadora (tras mark totp-setup)
/secret NOMBRE VALOR · guarda un secreto cifrado (luego borra tu mensaje)
/secrets · lista los secretos guardados
/account [nombre] · ver o cambiar cuenta de Claude
/project [nombre] · ver o cambiar proyecto
/agenda · personas que pueden pedirle cosas a Mark (/agenda help)
/suspend NOMBRE|todos · /resume NOMBRE · /cut CONEXIÓN · /catalog
/term [N|off] · ver las terminales de la ventana, seguir una desde aquí o soltarla
/k TECLAS · teclas para la terminal que sigues (/k 1, /k esc) · /pantalla [N] · lo que muestra
/restart · me reinicio (tus terminales siguen)
/help · esta ayuda

Aprobaciones: responde *si*/*no*, o tu código de 6 dígitos en las críticas. Con varias abiertas: *si 3*.
Mientras Claude trabaja puedes escribirle para corregirlo; lo toma al vuelo.`

func (b *Bridge) runCommand(say func(string), text string) {
	fields := strings.Fields(text)
	cmd, args := strings.ToLower(fields[0]), fields[1:]
	switch cmd {
	case "/help":
		say(helpText)
	case "/status":
		say(b.statusText())
	case "/stop":
		if b.dropProc(true, "killed") {
			say("⏹️ Cancelado. La sesión sigue; el próximo mensaje la retoma.")
		} else {
			say("No hay nada en curso.")
		}
	case "/kill":
		b.kill("/kill")
	case "/start":
		b.start(say, args)
	case "/clear":
		stopped := b.dropProc(true, "killed")
		b.mu.Lock()
		key := sessionKey(b.account, b.project)
		b.mu.Unlock()
		_ = b.Store.Delete(key)
		msg := "🧹 Sesión limpia. El próximo mensaje empieza desde cero, con las mismas indicaciones y configuración."
		if stopped {
			msg = "🧹 Corté la tarea en curso y limpié la sesión. El próximo mensaje empieza desde cero, con las mismas indicaciones y configuración."
		}
		say(msg)
	case "/new":
		if b.isBusy(say) {
			return
		}
		b.dropProc(false, "ok")
		b.mu.Lock()
		key := sessionKey(b.account, b.project)
		b.mu.Unlock()
		_ = b.Store.Delete(key)
		say("🆕 Sesión nueva. El próximo mensaje empieza desde cero.")
	case "/totp":
		b.confirmTOTP(say, args)
	case "/secret":
		b.storeSecret(say, args)
	case "/secrets":
		if b.Vault == nil {
			say("Los secretos no están disponibles.")
			return
		}
		names, _ := b.Vault.Names()
		if len(names) == 0 {
			say("No hay secretos guardados.")
			return
		}
		say("🔑 " + strings.Join(names, ", "))
	case "/account":
		b.switchOption(say, args, "cuenta", b.cfg.AccountNames(), keyAccount, &b.account)
	case "/project":
		b.switchOption(say, args, "proyecto", b.cfg.WorkFolderNames(), keyProject, &b.project)
	case "/agenda":
		b.agendaCommand(say, args)
	case "/suspend":
		b.suspendCommand(say, args)
	case "/resume":
		b.resumeCommand(say, args)
	case "/cut":
		b.cutCommand(say, args)
	case "/uncut":
		b.uncutCommand(say, args)
	case "/catalog":
		b.catalogCommand(say, args)
	case "/term", "/terminal":
		b.termCommand(say, args)
	case "/k", "/keys", "/teclas":
		b.keysCommand(say, args)
	case "/pantalla", "/screen":
		b.screenCommand(say, args)
	case "/restart":
		if err := b.Restart("restart", nil); err != nil {
			say("⚠️ No puedo reiniciarme: " + err.Error())
			return
		}
		say("🔄 Me reinicio en cuanto termine lo que está en curso. Tus terminales siguen abiertas.")
	case "/env":
		say("Le pasé a tu sesión los nombres de las variables; los valores se quedan con Mark.")
		go b.ownerEnv(text, originBar)
	default:
		say("No conozco " + cmd + ". Envía /help.")
	}
}

func (b *Bridge) start(say func(string), args []string) {
	b.mu.Lock()
	paused := b.paused
	b.mu.Unlock()
	if !paused {
		say("Ya estaba activo.")
		return
	}
	if b.verifier() != nil {
		if len(args) == 0 {
			say("Para reanudar envía /start con tu código de la app autenticadora (ej. /start 123456).")
			return
		}
		if !b.verifier().Verify(args[0]) {
			b.badCodeTo(say)
			return
		}
		b.resetBadCodes()
	}
	b.mu.Lock()
	b.paused = false
	b.mu.Unlock()
	_ = b.Store.Delete(keyPaused)
	b.Alerts.Send("Mark reanudado", "Se reanudó desde WhatsApp.", true)
	say("🟢 Reanudado.")
}

// isBusy replies and returns true when a task is running.
func (b *Bridge) isBusy(say func(string)) bool {
	b.mu.Lock()
	busy := b.busy
	b.mu.Unlock()
	if busy {
		say("Hay una tarea en curso. Espera a que termine o envía /stop.")
	}
	return busy
}

// switchOption lists the options or switches the selected one (account or project).
func (b *Bridge) switchOption(say func(string), args []string, label string, names []string, key string, current *string) {
	b.mu.Lock()
	cur := *current
	b.mu.Unlock()

	if len(args) == 0 {
		var sb strings.Builder
		sb.WriteString("*" + strings.ToUpper(label[:1]) + label[1:] + "s*\n")
		for _, n := range names {
			mark := "◦"
			if n == cur {
				mark = "●"
			}
			sb.WriteString(mark + " " + n + "\n")
		}
		say(strings.TrimSpace(sb.String()))
		return
	}
	name := args[0]
	found := false
	for _, n := range names {
		found = found || n == name
	}
	if !found {
		say(fmt.Sprintf("No existe la %s %q. Opciones: %s", label, name, strings.Join(names, ", ")))
		return
	}
	if name == cur {
		say(fmt.Sprintf("Ya estás en la %s *%s*.", label, name))
		return
	}
	if b.isBusy(say) {
		return
	}
	b.dropProc(false, "ok")
	b.mu.Lock()
	*current = name
	sid, _ := b.Store.Get(sessionKey(b.account, b.project))
	b.mu.Unlock()
	_ = b.Store.Set(key, name)

	note := "sesión nueva"
	if sid != "" {
		note = "retomo la sesión anterior"
	}
	say(fmt.Sprintf("✅ %s: *%s* (%s)", label, name, note))
}

func (b *Bridge) statusText() string {
	b.mu.Lock()
	paused, busy, live := b.paused, b.busy, b.proc != nil
	var since time.Time
	if b.turn != nil {
		since = b.turn.started
	}
	account, project, rate := b.account, b.project, b.rate
	b.mu.Unlock()

	var sb strings.Builder
	if paused {
		sb.WriteString("🔴 Detenido (/kill)\n")
	} else {
		sb.WriteString("🟢 Activo\n")
	}
	switch {
	case busy:
		fmt.Fprintf(&sb, "Claude: trabajando hace %s\n", human(time.Since(since)))
	case live:
		sb.WriteString("Claude: en espera (sesión abierta)\n")
	default:
		sb.WriteString("Claude: sin proceso\n")
	}
	if n := len(b.pending.List(pending.Approval)); n > 0 {
		fmt.Fprintf(&sb, "Aprobaciones pendientes: %d\n", n)
	}
	if n := len(b.pending.List(pending.Question)); n > 0 {
		fmt.Fprintf(&sb, "Preguntas pendientes: %d\n", n)
	}
	fmt.Fprintf(&sb, "Cuenta: %s\n", account)
	dir, _ := b.cfg.ProjectDir(project)
	fmt.Fprintf(&sb, "Proyecto: %s (%s)\n", project, dir)
	if sid, _ := b.Store.Get(sessionKey(account, project)); sid != "" {
		fmt.Fprintf(&sb, "Sesión: %s\n", sid[:min(8, len(sid))])
	} else {
		sb.WriteString("Sesión: nueva\n")
	}
	if len(rate.Windows) > 0 {
		var parts []string
		for _, w := range []struct{ key, label string }{{"five_hour", "5h"}, {"seven_day", "7d"}} {
			if win, ok := rate.Windows[w.key]; ok {
				parts = append(parts, fmt.Sprintf("%s %d%%", w.label, int(math.Round(win.Utilization*100))))
			}
		}
		if len(parts) > 0 {
			fmt.Fprintf(&sb, "Uso: %s\n", strings.Join(parts, " · "))
		}
	}
	totpState := "configurada"
	if b.verifier() == nil {
		totpState = "NO configurada"
	}
	alerts := "ntfy"
	if !b.Alerts.Enabled() {
		alerts = "solo log"
	}
	fmt.Fprintf(&sb, "App autenticadora: %s · Alertas: %s\n", totpState, alerts)
	if b.Delegates != nil {
		if people, err := b.Store.People(); err == nil && len(people) > 0 {
			active := 0
			for _, p := range people {
				if !p.Suspended {
					active++
				}
			}
			fmt.Fprintf(&sb, "Agenda: %d personas (%d activas)", len(people), active)
			if live := b.delegateSessions(); len(live) > 0 {
				fmt.Fprintf(&sb, " · en sesión: %s", strings.Join(live, ", "))
			}
			sb.WriteString("\n")
		}
	}
	if cuts := b.cuts(); len(cuts) > 0 {
		fmt.Fprintf(&sb, "✂️ Cortadas: %s\n", strings.Join(cuts, ", "))
	}
	fmt.Fprintf(&sb, "Encendido hace %s", human(time.Since(b.startedAt)))
	return sb.String()
}

func human(d time.Duration) string {
	d = d.Round(time.Second)
	h, m, s := int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60
	switch {
	case h > 0:
		return fmt.Sprintf("%dh %dm", h, m)
	case m > 0:
		return fmt.Sprintf("%dm %ds", m, s)
	default:
		return fmt.Sprintf("%ds", s)
	}
}

func (b *Bridge) storeSecret(say func(string), args []string) {
	if b.Vault == nil {
		say("Los secretos no están disponibles.")
		return
	}
	if len(args) < 2 {
		say("Uso: /secret NOMBRE VALOR")
		return
	}
	name, value := args[0], strings.Join(args[1:], " ")
	if err := b.Vault.Set(name, value); err != nil {
		say("⚠️ " + err.Error())
		return
	}
	b.Alerts.Send("Secreto guardado", "Se guardó el secreto "+name+" desde WhatsApp.", false)
	say("🔑 Guardé *" + name + "* cifrado. Borra tu mensaje del chat (Eliminar para todos).")
}

func (b *Bridge) pendingTOTP() *totp.Verifier {
	if b.TOTPPendingPath == "" {
		return nil
	}
	v, err := totp.Load(b.TOTPPendingPath)
	if err != nil {
		b.Log.Error("load pending totp", "err", err)
	}
	return v
}

// confirmTOTP activates the key created by `mark totp-setup` once the owner proves
// their app shows the right code.
func (b *Bridge) confirmTOTP(say func(string), args []string) {
	if b.verifier() != nil {
		say("La app autenticadora ya está activa.")
		return
	}
	pending := b.pendingTOTP()
	if pending == nil {
		say("No hay una app autenticadora por activar. En la PC ejecuta `mark totp-setup`.")
		return
	}
	if len(args) != 1 || !pending.Verify(args[0]) {
		say("❌ Código inválido. Envía /totp seguido del código actual de tu app.")
		return
	}
	if err := os.Rename(b.TOTPPendingPath, b.TOTPKeyPath); err != nil {
		say("⚠️ No pude guardar la llave: " + err.Error())
		return
	}
	b.mu.Lock()
	b.totpActive = pending
	b.mu.Unlock()
	b.Alerts.Send("App autenticadora activada", "Las acciones críticas ahora piden tu código.", true)
	say("✅ App autenticadora activada. Las acciones críticas y /start te pedirán el código.")
}

// Command runs an owner command (from Mark's window) and returns what it would
// have replied, instead of sending it to WhatsApp. Codes and checks are the same.
func (b *Bridge) Command(text string) []string {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "/") {
		return []string{"Los comandos empiezan con /."}
	}
	_ = b.Store.LogMessage("in", "[ventana] "+redactCommand(text))
	var out []string
	b.runCommand(func(s string) { out = append(out, s) }, text)
	return out
}

// redactCommand keeps secrets and codes out of the message log.
func redactCommand(text string) string {
	f := strings.Fields(text)
	if strings.EqualFold(f[0], "/env") {
		if vars, _, err := parsePaste(text); err == nil {
			return "/env [" + envNames(vars) + ": valores ocultos]"
		}
		return "/env [valores ocultos]"
	}
	if strings.EqualFold(f[0], "/secret") && len(f) > 2 {
		return strings.Join(f[:2], " ") + " ***"
	}
	if n := len(f); n > 1 && isCode(f[n-1]) {
		f[n-1] = "******"
	}
	return strings.Join(f, " ")
}
