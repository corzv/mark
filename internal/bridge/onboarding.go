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

	"rsc.io/qr"

	"mark/internal/grants"
	"mark/internal/store"
	"mark/internal/totp"
)

// Onboarding: adding someone to the agenda tells them nothing. The owner picks
// their permissions and, when ready, sends the onboarding: Mark introduces itself,
// says what they can ask for and gives them their own authenticator, which they
// use to confirm sensitive actions (merges, reviews, deploys). The QR is deleted
// from the chat for everyone as soon as they activate it, or after a day if they
// don't (then it no longer works). The authenticator doesn't expire: sending the
// onboarding again with "renew" replaces it.

// PersonMedia sends and deletes the onboarding QR and key (the WhatsApp client does both).
type PersonMedia interface {
	SendImageTo(ctx context.Context, phone, path, caption string) (chat, id string, err error)
	SendTextTo(ctx context.Context, phone, text string) (chat, id string, err error)
	Revoke(ctx context.Context, chat, id string) error
}

// qrLifetime is how long an unused QR stays in the chat and keeps working.
const qrLifetime = 24 * time.Hour

func personSecretName(id int64) string { return "person-totp-" + strconv.FormatInt(id, 10) }

// personVerifier is someone's authenticator (nil when there is none).
func (b *Bridge) personVerifier(id int64) *totp.Verifier {
	b.dmu.Lock()
	defer b.dmu.Unlock()
	if v := b.pverif[id]; v != nil {
		return v
	}
	if b.Vault == nil {
		return nil
	}
	sec, err := b.Vault.Get(personSecretName(id))
	if err != nil || sec == "" {
		return nil
	}
	v := totp.New(sec)
	b.pverif[id] = v
	return v
}

func (b *Bridge) forgetVerifier(id int64) {
	b.dmu.Lock()
	delete(b.pverif, id)
	delete(b.codeOK, id)
	b.dmu.Unlock()
}

// recentCode reports whether someone confirmed with their code within the grace
// window: right after proving it's them, the next sensitive steps of the same
// work (env, then the redeploy) don't ask again.
func (b *Bridge) recentCode(id int64) bool {
	grace := b.cfg.Permissions.CodeGrace
	if grace == 0 {
		grace = 10 * time.Minute
	}
	b.dmu.Lock()
	defer b.dmu.Unlock()
	at, ok := b.codeOK[id]
	return ok && grace > 0 && time.Since(at) < grace
}

func (b *Bridge) setCodeOK(id int64, ok bool) {
	b.dmu.Lock()
	defer b.dmu.Unlock()
	if !ok {
		delete(b.codeOK, id)
		return
	}
	if b.codeOK == nil {
		b.codeOK = map[int64]time.Time{}
	}
	b.codeOK[id] = time.Now()
}

func (b *Bridge) clearAllCodes() {
	b.dmu.Lock()
	b.codeOK = nil
	b.dmu.Unlock()
}

// personCode handles a 6-digit code someone sent: an answer to a confirmation
// Mark is waiting for, or the activation of their authenticator.
func (b *Bridge) personCode(p store.Person, code string) {
	b.dmu.Lock()
	ch := b.codeWait[p.ID]
	b.dmu.Unlock()
	if ch != nil {
		select {
		case ch <- code:
		default:
		}
		return
	}
	auth, _ := b.Store.PersonAuth(p.ID)
	switch auth.State {
	case store.AuthPending:
		v := b.personVerifier(p.ID)
		if v == nil || !v.Verify(code) {
			b.sendToPerson(p, "❌ Ese código no coincide. Revisa que sea el de *Mark* en tu app autenticadora y mándalo de nuevo.")
			return
		}
		_ = b.Store.SetAuthState(p.ID, store.AuthActive)
		b.deleteQR(auth)
		b.sendToPerson(p, "✅ Listo, tu autenticador quedó activado. Borré el QR del chat. Cuando haga falta confirmar algo te pediré un código.")
		b.reply(fmt.Sprintf("🔐 *%s* activó su autenticador.", p.Name))
		b.Alerts.Send("Autenticador activado", p.Name, false)
	case store.AuthExpired:
		b.sendToPerson(p, "Ese QR ya venció. Pídele a "+b.ownerLabel()+" que te reenvíe el onboarding.")
	default:
		b.sendToPerson(p, "No tengo nada pendiente que necesite tu código.")
	}
}

// askPersonCode waits for the person's own authenticator code before a sensitive action.
func (b *Bridge) askPersonCode(ctx context.Context, p store.Person, input map[string]any, detail, reason string) (bool, map[string]any, string) {
	auth, _ := b.Store.PersonAuth(p.ID)
	v := b.personVerifier(p.ID)
	if auth.State == store.AuthActive && v != nil && b.recentCode(p.ID) {
		b.reply(fmt.Sprintf("ℹ️ *%s* · %s (confirmó con su código hace poco)\n%s", p.Name, reason, detail))
		return true, input, ""
	}
	if auth.State != store.AuthActive || v == nil {
		return false, nil, fmt.Sprintf("This needs %s's authenticator code, and their authenticator isn't active. Tell them to activate it with the QR from the onboarding, or to ask %s to send it again. Don't try another way.", p.Name, b.ownerLabel())
	}
	ch := make(chan string, 1)
	b.dmu.Lock()
	if b.codeWait[p.ID] != nil {
		b.dmu.Unlock()
		return false, nil, "Another confirmation is already waiting for their code. Do one sensitive action at a time."
	}
	b.codeWait[p.ID] = ch
	b.dmu.Unlock()
	defer func() {
		b.dmu.Lock()
		delete(b.codeWait, p.ID)
		b.dmu.Unlock()
	}()

	b.sendToPerson(p, "🔐 Para confirmar que eres tú, mándame el código de 6 dígitos de tu autenticador de Mark.\n"+detail)
	timer := time.NewTimer(b.cfg.Permissions.Timeout)
	defer timer.Stop()
	for tries := 1; ; tries++ {
		select {
		case code := <-ch:
			if v.Verify(code) {
				b.setCodeOK(p.ID, true)
				b.reply(fmt.Sprintf("ℹ️ *%s* confirmó con su código · %s\n%s", p.Name, reason, detail))
				return true, input, ""
			}
			if tries >= maxPersonCodeTries {
				b.tripPerson(p, fmt.Sprintf("%d códigos incorrectos", tries))
				return false, nil, "Access suspended after wrong codes. Stop."
			}
			b.sendToPerson(p, fmt.Sprintf("❌ Código incorrecto (%d/%d). Intenta de nuevo.", tries, maxPersonCodeTries))
		case <-ctx.Done():
			return false, nil, "Confirmation cancelled."
		case <-timer.C:
			b.sendToPerson(p, "⌛ No llegó el código a tiempo; no lo hice.")
			return false, nil, "The person didn't send their code in time; the action was not done."
		}
	}
}

// SendOnboarding introduces Mark to someone and tells them what they may ask for.
// renew replaces their authenticator (always done when they don't have an active one).
func (b *Bridge) SendOnboarding(name string, renew bool, code string) (string, error) {
	if err := b.VerifyCode(code); err != nil {
		return "", err
	}
	p, err := b.Store.PersonByName(name)
	if err != nil {
		return "", err
	}
	set := b.accessOf(p)
	if set.Empty() {
		return "", errors.New("dale al menos un permiso antes de mandarle el onboarding")
	}
	auth, _ := b.Store.PersonAuth(p.ID)
	needQR := renew || auth.State != store.AuthActive
	media, _ := b.Messenger.(PersonMedia)
	if needQR && (media == nil || b.Vault == nil) {
		return "", errors.New("no puedo mandar el QR del autenticador desde esta instalación")
	}

	b.sendToPerson(p, b.onboardingText(p, set, needQR))
	if needQR {
		if err := b.sendAuthQR(p, auth, media); err != nil {
			b.Log.Error("onboarding qr", "person", p.Name, "err", err)
			return "", fmt.Errorf("mandé la presentación, pero no el QR: %w", err)
		}
	}
	if err := b.Store.MarkOnboarded(p.ID); err != nil {
		return "", err
	}
	b.refreshDelegate(p.ID)
	b.Alerts.Send("Onboarding enviado", p.Name, false)
	if needQR {
		return fmt.Sprintf("Le mandé el onboarding a *%s* con un autenticador nuevo. El QR se borra del chat al activarlo, o en 24 h.", p.Name), nil
	}
	return fmt.Sprintf("Le mandé el onboarding a *%s*; su autenticador sigue igual.", p.Name), nil
}

// onboardingText is the introduction, written by Mark itself (not by Claude).
func (b *Bridge) onboardingText(p store.Person, set grants.Set, withQR bool) string {
	owner := b.ownerLabel()
	short := firstName(owner)
	var sb strings.Builder
	fmt.Fprintf(&sb, "Hola %s 👋 Soy *Mark*, el asistente de %s. Desde ahora puedes pedirme cosas por este chat. Tienes acceso a:\n", firstName(p.Name), owner)
	names := make([]string, 0, len(set.Folders))
	for n := range set.Folders {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		fmt.Fprintf(&sb, "• Los repositorios y archivos de la carpeta *%s* en la PC de %s (leer y editar)\n", n, short)
	}
	o := b.grantsEnv().Owner
	if set.GitHub.Any() {
		fmt.Fprintf(&sb, "• GitHub: %s\n", accountsES(set.GitHub, false, o, short))
	}
	if set.Vercel.Any() {
		fmt.Fprintf(&sb, "• Vercel: %s\n", accountsES(set.Vercel, true, o, short))
	}
	for _, c := range set.CLIs {
		if info := grants.CLIByKey(c); info != nil {
			fmt.Fprintf(&sb, "• %s\n", info.Name)
		}
	}
	for _, c := range set.Conns {
		fmt.Fprintf(&sb, "• La conexión *%s*\n", c)
	}
	sb.WriteString("\nLo normal lo hago al momento. Para acciones sensibles (merge, revisar o aprobar PRs, releases, deploys) te pediré un código de tu app autenticadora, para confirmar que de verdad eres tú.\n")
	fmt.Fprintf(&sb, "\nTe recomiendo guardar este número en tus contactos (por ejemplo, *Mark %s*), para que WhatsApp no lo tome como spam y no se pierdan mis mensajes.\n", short)
	if withQR {
		sb.WriteString("\nPara activarlo: escanea el QR que te mando con Google Authenticator, Authy, 1Password o similar, y mándame el código de 6 dígitos que aparece. Si prefieres escribir la clave a mano, va sola en el mensaje después del QR. Al activarlo borro los dos del chat; si no lo activas, se borran y dejan de servir en 24 h.")
	} else {
		sb.WriteString("\nTu autenticador sigue siendo el mismo.")
	}
	return sb.String()
}

func firstName(n string) string {
	if f := strings.Fields(n); len(f) > 0 {
		return f[0]
	}
	return n
}

// accessLines describes someone's permissions for people.
func accessLines(set grants.Set, o grants.Owner, owner string) []string {
	var out []string
	names := make([]string, 0, len(set.Folders))
	for n := range set.Folders {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		out = append(out, "Carpeta *"+n+"* (leer y editar)")
	}
	if set.GitHub.Any() {
		out = append(out, "GitHub: "+accountsES(set.GitHub, false, o, owner))
	}
	if set.Vercel.Any() {
		out = append(out, "Vercel: "+accountsES(set.Vercel, true, o, owner))
	}
	for _, c := range set.CLIs {
		if info := grants.CLIByKey(c); info != nil {
			out = append(out, info.Name)
		}
	}
	for _, c := range set.Conns {
		out = append(out, "Conexión *"+c+"*")
	}
	return out
}

// sendAuthQR gives someone a new authenticator and sends its QR.
func (b *Bridge) sendAuthQR(p store.Person, old store.Auth, media PersonMedia) error {
	b.deleteQR(old) // an older QR must not keep working in the chat
	key, err := totp.Generate(p.Name + " · " + b.ownerLabel())
	if err != nil {
		return err
	}
	if err := b.Vault.Set(personSecretName(p.ID), key.Secret()); err != nil {
		return err
	}
	b.forgetVerifier(p.ID)
	if err := b.Store.NewPersonAuth(p.ID); err != nil {
		return err
	}
	code, err := qr.Encode(key.URL(), qr.M)
	if err != nil {
		return err
	}
	code.Scale = 8
	dir := filepath.Join(b.cfg.DataDir, "run")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(dir, fmt.Sprintf("person-%d-qr.png", p.ID))
	if err := os.WriteFile(path, code.PNG(), 0o600); err != nil {
		return err
	}
	defer os.Remove(path)
	caption := "Escanéalo con tu app autenticadora y mándame el código de 6 dígitos. La clave para escribirla a mano va en el siguiente mensaje."
	ctx, cancel := context.WithTimeout(b.root, time.Minute)
	defer cancel()
	chat, id, err := media.SendImageTo(ctx, p.Phone, path, caption)
	if err != nil {
		return err
	}
	ids := []string{id}
	// The key alone in its own message, so it copies with a long press.
	if _, keyID, err := media.SendTextTo(ctx, p.Phone, key.Secret()); err == nil {
		ids = append(ids, keyID)
	} else {
		b.Log.Warn("send manual key", "person", p.Name, "err", err)
	}
	_ = b.Store.LogContactMessage("out", p.Phone, p.Name, "[QR y clave del autenticador]")
	b.mirror(p, false, "[QR y clave del autenticador]")
	return b.Store.SetAuthQR(p.ID, chat, strings.Join(ids, ","))
}

// deleteQR deletes the QR message for everyone, if it's still in the chat.
func (b *Bridge) deleteQR(a store.Auth) {
	if a.QRID == "" {
		return
	}
	media, ok := b.Messenger.(PersonMedia)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(b.root, 30*time.Second)
	defer cancel()
	var left []string // messages that couldn't be deleted yet
	for _, id := range strings.Split(a.QRID, ",") {
		if err := media.Revoke(ctx, a.QRChat, id); err != nil {
			b.Log.Warn("delete onboarding qr", "person_id", a.PersonID, "err", err)
			left = append(left, id)
		}
	}
	if len(left) > 0 {
		_ = b.Store.SetAuthQRIDs(a.PersonID, strings.Join(left, ",")) // retried by the sweeper
		return
	}
	_ = b.Store.ClearAuthQR(a.PersonID)
}

// sweepQRs deletes QRs nobody activated in time (and disables them), and any QR
// left in a chat after activation.
func (b *Bridge) sweepQRs() {
	auths, err := b.Store.AuthsWithQR()
	if err != nil {
		return
	}
	for _, a := range auths {
		switch {
		case a.State == store.AuthPending && time.Since(a.QRSent) > qrLifetime:
			if b.Vault != nil {
				_ = b.Vault.Delete(personSecretName(a.PersonID))
			}
			b.forgetVerifier(a.PersonID)
			_ = b.Store.SetAuthState(a.PersonID, store.AuthExpired)
			b.deleteQR(a)
			name := "alguien"
			if people, err := b.Store.People(); err == nil {
				for _, p := range people {
					if p.ID == a.PersonID {
						name = p.Name
					}
				}
			}
			b.reply(fmt.Sprintf("⌛ *%s* no activó su autenticador en 24 h: borré el QR y ya no sirve. Reenvíale el onboarding desde la agenda.", name))
		case a.State != store.AuthPending:
			b.deleteQR(a)
		}
	}
}

// sweepLoop runs sweepQRs every few minutes while Mark runs.
func (b *Bridge) sweepLoop() {
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	select {
	case <-b.root.Done():
		return
	case <-time.After(30 * time.Second): // let WhatsApp connect first
	}
	for {
		b.sweepQRs()
		select {
		case <-b.root.Done():
			return
		case <-t.C:
		}
	}
}
