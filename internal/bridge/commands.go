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
/new · empieza una sesión nueva
/totp CÓDIGO · activa la app autenticadora (tras mark totp-setup)
/secret NOMBRE VALOR · guarda un secreto cifrado (luego borra tu mensaje)
/secrets · lista los secretos guardados
/account [nombre] · ver o cambiar cuenta de Claude
/project [nombre] · ver o cambiar proyecto
/agenda · personas que pueden pedirle cosas a Mark (/agenda help)
/suspend NOMBRE|todos · /resume NOMBRE · /cut CONEXIÓN · /catalog
/help · esta ayuda

Aprobaciones: responde *si*/*no*, o tu código de 6 dígitos en las críticas. Con varias abiertas: *si 3*.
Mientras Claude trabaja puedes escribirle para corregirlo; lo toma al vuelo.`

func (b *Bridge) handleCommand(text string) {
	fields := strings.Fields(text)
	cmd, args := strings.ToLower(fields[0]), fields[1:]
	switch cmd {
	case "/help":
		b.reply(helpText)
	case "/status":
		b.reply(b.statusText())
	case "/stop":
		if b.dropProc(true, "killed") {
			b.reply("⏹️ Cancelado. La sesión sigue; el próximo mensaje la retoma.")
		} else {
			b.reply("No hay nada en curso.")
		}
	case "/kill":
		b.kill("/kill")
	case "/start":
		b.start(args)
	case "/new":
		if b.isBusy() {
			return
		}
		b.dropProc(false, "ok")
		b.mu.Lock()
		key := sessionKey(b.account, b.project)
		b.mu.Unlock()
		_ = b.Store.Delete(key)
		b.reply("🆕 Sesión nueva. El próximo mensaje empieza desde cero.")
	case "/totp":
		b.confirmTOTP(args)
	case "/secret":
		b.storeSecret(args)
	case "/secrets":
		if b.Vault == nil {
			b.reply("Los secretos no están disponibles.")
			return
		}
		names, _ := b.Vault.Names()
		if len(names) == 0 {
			b.reply("No hay secretos guardados.")
			return
		}
		b.reply("🔑 " + strings.Join(names, ", "))
	case "/account":
		b.switchOption(args, "cuenta", b.cfg.AccountNames(), keyAccount, &b.account)
	case "/project":
		b.switchOption(args, "proyecto", b.cfg.ProjectNames(), keyProject, &b.project)
	case "/agenda":
		b.agendaCommand(args)
	case "/suspend":
		b.suspendCommand(args)
	case "/resume":
		b.resumeCommand(args)
	case "/cut":
		b.cutCommand(args)
	case "/uncut":
		b.uncutCommand(args)
	case "/catalog":
		b.catalogCommand(args)
	default:
		b.reply("No conozco " + cmd + ". Envía /help.")
	}
}

func (b *Bridge) start(args []string) {
	b.mu.Lock()
	paused := b.paused
	b.mu.Unlock()
	if !paused {
		b.reply("Ya estaba activo.")
		return
	}
	if b.verifier() != nil {
		if len(args) == 0 {
			b.reply("Para reanudar envía /start con tu código de la app autenticadora (ej. /start 123456).")
			return
		}
		if !b.verifier().Verify(args[0]) {
			b.badCode()
			return
		}
		b.resetBadCodes()
	}
	b.mu.Lock()
	b.paused = false
	b.mu.Unlock()
	_ = b.Store.Delete(keyPaused)
	b.Alerts.Send("Mark reanudado", "Se reanudó desde WhatsApp.", true)
	b.reply("🟢 Reanudado.")
}

// isBusy replies and returns true when a task is running.
func (b *Bridge) isBusy() bool {
	b.mu.Lock()
	busy := b.busy
	b.mu.Unlock()
	if busy {
		b.reply("Hay una tarea en curso. Espera a que termine o envía /stop.")
	}
	return busy
}

// switchOption lists the options or switches the selected one (account or project).
func (b *Bridge) switchOption(args []string, label string, names []string, key string, current *string) {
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
		b.reply(strings.TrimSpace(sb.String()))
		return
	}
	name := args[0]
	found := false
	for _, n := range names {
		found = found || n == name
	}
	if !found {
		b.reply(fmt.Sprintf("No existe la %s %q. Opciones: %s", label, name, strings.Join(names, ", ")))
		return
	}
	if name == cur {
		b.reply(fmt.Sprintf("Ya estás en la %s *%s*.", label, name))
		return
	}
	if b.isBusy() {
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
	b.reply(fmt.Sprintf("✅ %s: *%s* (%s)", label, name, note))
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
	fmt.Fprintf(&sb, "Proyecto: %s (%s)\n", project, b.cfg.Projects[project])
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

func (b *Bridge) storeSecret(args []string) {
	if b.Vault == nil {
		b.reply("Los secretos no están disponibles.")
		return
	}
	if len(args) < 2 {
		b.reply("Uso: /secret NOMBRE VALOR")
		return
	}
	name, value := args[0], strings.Join(args[1:], " ")
	if err := b.Vault.Set(name, value); err != nil {
		b.reply("⚠️ " + err.Error())
		return
	}
	b.Alerts.Send("Secreto guardado", "Se guardó el secreto "+name+" desde WhatsApp.", false)
	b.reply("🔑 Guardé *" + name + "* cifrado. Borra tu mensaje del chat (Eliminar para todos).")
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
func (b *Bridge) confirmTOTP(args []string) {
	if b.verifier() != nil {
		b.reply("La app autenticadora ya está activa.")
		return
	}
	pending := b.pendingTOTP()
	if pending == nil {
		b.reply("No hay una app autenticadora por activar. En la PC ejecuta `mark totp-setup`.")
		return
	}
	if len(args) != 1 || !pending.Verify(args[0]) {
		b.reply("❌ Código inválido. Envía /totp seguido del código actual de tu app.")
		return
	}
	if err := os.Rename(b.TOTPPendingPath, b.TOTPKeyPath); err != nil {
		b.reply("⚠️ No pude guardar la llave: " + err.Error())
		return
	}
	b.mu.Lock()
	b.totpActive = pending
	b.mu.Unlock()
	b.Alerts.Send("App autenticadora activada", "Las acciones críticas ahora piden tu código.", true)
	b.reply("✅ App autenticadora activada. Las acciones críticas y /start te pedirán el código.")
}
