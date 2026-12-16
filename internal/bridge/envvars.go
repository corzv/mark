package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"mark/internal/grants"
	"mark/internal/projects"
	"mark/internal/store"
	"mark/internal/wa"
)

// Vercel environment variables, without their values ever reaching Claude,
// Mark's database or anyone's chat copy.
//
// Someone pastes their .env after /env (comments and all). Mark catches that
// message before anything else, keeps the values in memory for a while, and
// tells the session only the names. The session works out the project and the
// environments from the conversation (asking if it must) and calls set_env,
// which stores the held values as sensitive variables through Vercel's API (the
// value goes on stdin) — with the person's authenticator code for someone in
// the agenda.

var (
	envKey     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)
	envTargets = map[string]string{"production": "production", "prod": "production", "produccion": "production", "producción": "production",
		"preview": "preview", "development": "development", "dev": "development", "desarrollo": "development"}
)

// envPasteTTL is how long pasted values wait for set_env.
const envPasteTTL = 30 * time.Minute

type envVar struct{ key, value string }

// envPaste is a pasted .env waiting for set_env (values in memory only).
type envPaste struct {
	vars []envVar
	hint string // anything written on /env's line (a project, environments…)
	at   time.Time
}

func envNames(vars []envVar) string {
	n := make([]string, len(vars))
	for i, v := range vars {
		n[i] = v.key
	}
	return strings.Join(n, ", ")
}

// envLine is a KEY=value line as found in a .env.
var envLine = regexp.MustCompile(`^\s*(export\s+)?([A-Za-z_][A-Za-z0-9_.-]*)\s*=\s*(\S.*)$`)

// looksLikeEnv reports whether a message carries pasted variables without /env:
// two KEY=value lines, or one whose name is in capitals with a value of some
// length (API_KEY=sk_live_…). "x=5" in a sentence doesn't count.
func looksLikeEnv(text string) bool {
	n, strong := 0, false
	for _, l := range strings.Split(text, "\n") {
		m := envLine.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		n++
		if strings.ToUpper(m[2]) == m[2] && len(strings.Trim(m[3], `"' `)) >= 6 {
			strong = true
		}
	}
	return n >= 2 || strong
}

// splitEnv separates pasted variables from the rest of a message (what the
// person asks for around them), so the session gets the words but no values.
func splitEnv(text string) (paste, prose string) {
	var env, rest []string
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		m := envLine.FindStringSubmatch(l)
		if m == nil {
			if t := strings.TrimSpace(l); strings.HasPrefix(t, "#") {
				env = append(env, l)
			} else {
				rest = append(rest, l)
			}
			continue
		}
		env = append(env, l)
		if v := strings.TrimSpace(m[3]); strings.HasPrefix(v, `"`) && strings.Count(v, `"`) == 1 {
			for i+1 < len(lines) { // a quoted value over several lines
				i++
				env = append(env, lines[i])
				if strings.Contains(lines[i], `"`) {
					break
				}
			}
		}
	}
	return "/env\n" + strings.Join(env, "\n"), strings.TrimSpace(strings.Join(rest, "\n"))
}

// isEnvCommand reports whether a message is /env (it must never go anywhere else as is).
func isEnvCommand(text string) bool {
	f := strings.Fields(text)
	return len(f) > 0 && strings.EqualFold(f[0], "/env")
}

// parsePaste reads a pasted .env after /env: KEY=value lines, export, quotes
// (multi-line inside double quotes), # comments (whole lines or after an unquoted
// value), blank lines. Lines that aren't variables are skipped. Whatever else is
// on /env's own line comes back as the hint.
func parsePaste(text string) ([]envVar, string, error) {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	first := strings.Fields(lines[0])[1:]
	var hint []string
	body := lines[1:]
	for _, w := range first {
		if strings.Contains(w, "=") {
			body = append([]string{w}, body...)
		} else {
			hint = append(hint, w)
		}
	}
	var vars []envVar
	set := func(k, v string) {
		if i := slices.IndexFunc(vars, func(x envVar) bool { return x.key == k }); i >= 0 {
			vars[i].value = v
		} else {
			vars = append(vars, envVar{k, v})
		}
	}
	for i := 0; i < len(body); i++ {
		l := strings.TrimSpace(body[i])
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		l = strings.TrimSpace(strings.TrimPrefix(l, "export "))
		k, v, ok := strings.Cut(l, "=")
		k = strings.TrimSpace(k)
		if !ok || !envKey.MatchString(k) {
			continue
		}
		v = strings.TrimSpace(v)
		switch {
		case strings.HasPrefix(v, `"`):
			// Double quotes may span lines (keys, certificates) and hold escapes.
			rest := v[1:]
			for !strings.Contains(rest, `"`) && i+1 < len(body) {
				i++
				rest += "\n" + strings.TrimRight(body[i], "\r")
			}
			end := strings.LastIndex(rest, `"`)
			if end < 0 {
				return nil, "", fmt.Errorf("a %s le falta la comilla de cierre", k)
			}
			v = strings.NewReplacer(`\n`, "\n", `\"`, `"`).Replace(rest[:end])
		case strings.HasPrefix(v, "'"):
			if end := strings.LastIndex(v[1:], "'"); end >= 0 {
				v = v[1 : end+1]
			}
		default:
			if j := strings.Index(v, " #"); j >= 0 {
				v = strings.TrimSpace(v[:j])
			}
		}
		set(k, v)
	}
	if len(vars) == 0 {
		return nil, strings.Join(hint, " "), errors.New("no encontré ninguna variable (NOMBRE=valor)")
	}
	return vars, strings.Join(hint, " "), nil
}

func (b *Bridge) holdPaste(id int64, p envPaste) {
	b.notesMu.Lock()
	defer b.notesMu.Unlock()
	if b.envPastes == nil {
		b.envPastes = map[int64]envPaste{}
	}
	b.envPastes[id] = p
}

func (b *Bridge) heldPaste(id int64) (envPaste, bool) {
	b.notesMu.Lock()
	defer b.notesMu.Unlock()
	p, ok := b.envPastes[id]
	if ok && time.Since(p.at) > envPasteTTL {
		delete(b.envPastes, id)
		return p, false
	}
	return p, ok
}

func (b *Bridge) dropPaste(id int64) {
	b.notesMu.Lock()
	defer b.notesMu.Unlock()
	delete(b.envPastes, id)
}

// pasteNote is what the session gets instead of the pasted .env.
func pasteNote(who string, p envPaste) string {
	note := fmt.Sprintf("[%s pasted environment variables with /env: %s. Mark holds the values for 30 minutes; they are hidden from you and you must never ask for them.", who, envNames(p.vars))
	if p.hint != "" {
		note += fmt.Sprintf(" On /env's line they wrote: %q.", p.hint)
	}
	return note + " To store them in Vercel, call set_env with the project and the environments (production, preview, development) once you know where they go from the conversation; if that isn't clear, ask in one line.]"
}

// firstChars shows the start of a key in an error without revealing a value.
func firstChars(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

// envAPI stores one variable through Vercel's API, the request body (with the
// value) on stdin. A var, for tests.
var envAPI = func(ctx context.Context, team, project string, body []byte) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "vercel", "api", "/v10/projects/"+project+"/env?upsert=true", "--scope", team, "-X", "POST", "--input", "-", "--raw")
	projects.Hide(cmd)
	cmd.Stdin = strings.NewReader(string(body))
	return cmd.CombinedOutput()
}

// envTarget is where variables go.
type envTarget struct{ team, project string }

// resolveEnvTeam finds the project's Vercel team and checks it is one the person
// (set) may use; set nil is the owner.
func (b *Bridge) resolveEnvTeam(project string, set *grants.Set) (envTarget, error) {
	t := envTarget{project: project}
	if team, proj, ok := strings.Cut(project, "/"); ok {
		t.team, t.project = team, proj
	}
	if t.team == "" {
		var teams []string
		if b.Projects != nil {
			teams = b.Projects.VercelTeams(t.project)
		}
		switch len(teams) {
		case 0:
			return t, fmt.Errorf("no encuentro el proyecto %s en Vercel", t.project)
		case 1:
			t.team = teams[0]
		default:
			return t, fmt.Errorf("%s existe en varios equipos (%s): usa EQUIPO/%s", t.project, strings.Join(teams, ", "), t.project)
		}
	}
	if set == nil {
		return t, nil
	}
	o := b.grantsEnv().Owner
	if o.Vercel == "" {
		return t, errors.New("no sé cuál es la cuenta de Vercel de " + b.ownerLabel())
	}
	if slug := o.TeamSlug(t.team); slug != "" {
		t.team = slug
	}
	if !set.Vercel.Allows(t.team, o.PersonalTeam(t.team)) {
		return t, fmt.Errorf("el equipo %s de Vercel no está entre sus permisos", teamLabel(o, t.team))
	}
	return t, nil
}

// normTargets reads environment names (production, prod, preview, dev…).
func normTargets(in []string) ([]string, error) {
	var out []string
	for _, w := range in {
		for _, part := range strings.FieldsFunc(strings.ToLower(w), func(r rune) bool { return r == ',' || r == ' ' }) {
			t := envTargets[part]
			if t == "" {
				return nil, fmt.Errorf("entorno desconocido %q: usa production, preview o development", part)
			}
			if !slices.Contains(out, t) {
				out = append(out, t)
			}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("falta el entorno: production, preview o development")
	}
	return out, nil
}

// applyEnv stores every variable; the result never carries a value.
func (b *Bridge) applyEnv(ctx context.Context, t envTarget, targets []string, vars []envVar) (string, error) {
	var failed []string
	for _, v := range vars {
		kind := "sensitive" // can't be read back, by anyone
		if slices.Contains(targets, "development") {
			kind = "encrypted" // Vercel doesn't allow sensitive values in development
		}
		body, _ := json.Marshal(map[string]any{"key": v.key, "value": v.value, "type": kind, "target": targets})
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		out, err := envAPI(cctx, t.team, t.project, body)
		cancel()
		if err != nil {
			msg := strings.TrimSpace(strings.ReplaceAll(string(out), v.value, "•••"))
			b.Log.Warn("vercel env not set", "project", t.project, "team", t.team, "key", v.key, "err", err)
			failed = append(failed, v.key+": "+firstChars(lastLine(msg), 160))
		}
	}
	where := fmt.Sprintf("*%s* (%s)", t.project, strings.Join(targets, ", "))
	if len(failed) == len(vars) {
		return "", fmt.Errorf("no pude guardar ninguna en %s:\n%s", where, strings.Join(failed, "\n"))
	}
	msg := fmt.Sprintf("Guardé %s en %s como variables secretas. Se aplican en el próximo deploy.", envNames(vars), where)
	if len(failed) > 0 {
		msg += "\nFallaron:\n" + strings.Join(failed, "\n")
	}
	return msg, nil
}

func lastLine(s string) string {
	l := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(l[len(l)-1])
}

// forgetMessage deletes a message with values from Mark's side of the chat.
func (b *Bridge) forgetMessage(in wa.Incoming) {
	d, ok := b.Messenger.(interface {
		DeleteForMe(ctx context.Context, chat, id string, sent time.Time) error
	})
	if !ok || in.Chat == "" || in.ID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(b.root, 20*time.Second)
	defer cancel()
	if err := d.DeleteForMe(ctx, in.Chat, in.ID, in.Time); err != nil {
		b.Log.Warn("message with env values not deleted", "err", err)
	}
}

// takePaste reads a pasted .env (id: the person, 0 the owner) and returns what
// to log and what the session gets; ok false when there was nothing to keep.
func (b *Bridge) takePaste(id int64, who, text string) (logged, note string, ok bool) {
	vars, hint, err := parsePaste(text)
	if err != nil {
		return "/env [sin variables]", "", false
	}
	p := envPaste{vars: vars, hint: hint, at: time.Now()}
	b.holdPaste(id, p)
	logged = "/env " + strings.TrimSpace(hint+" ") + "[" + envNames(vars) + ": valores ocultos]"
	return logged, pasteNote(who, p), true
}

// personEnv handles /env, or pasted variables, from someone in the agenda.
func (b *Bridge) personEnv(p store.Person, in wa.Incoming) {
	go b.forgetMessage(in)
	text, prose := in.Text, ""
	if !isEnvCommand(text) {
		text, prose = splitEnv(text)
	}
	logged, note, ok := b.takePaste(p.ID, p.Name, text)
	if prose != "" {
		logged += "\n" + prose
		note += "\n\n" + prose
	}
	_ = b.Store.LogContactMessage("in", p.Phone, p.Name, logged)
	b.mirror(p, true, logged)
	if !ok {
		b.sendToPerson(p, "⚠️ No encontré variables. Pega tu .env después de /env, en el mismo mensaje:\n/env\nNOMBRE=valor\nOTRA=valor")
		return
	}
	if !b.accessOf(p).Vercel.Any() {
		b.dropPaste(p.ID)
		b.sendToPerson(p, "No tienes acceso a Vercel. Pídeselo a "+b.ownerLabel()+".")
		return
	}
	b.delegateSubmit(p, note)
}

// ownerEnv handles /env, or pasted variables, from the owner (WhatsApp, the window or the bar).
func (b *Bridge) ownerEnv(text, origin string) {
	prose := ""
	if !isEnvCommand(text) {
		text, prose = splitEnv(text)
	}
	logged, note, ok := b.takePaste(0, "The owner", text)
	if prose != "" {
		logged += "\n" + prose
		note += "\n\n" + prose
	}
	_ = b.Store.LogMessage("in", logged)
	if !ok {
		b.out(origin, "error", "⚠️ No encontré variables. Pega tu .env después de /env, en el mismo mensaje.")
		return
	}
	b.submitFrom(note, origin)
}

// SetEnv is set_env for the owner: the held values go to the project.
func (b *Bridge) SetEnv(ctx context.Context, project string, environments []string) string {
	return b.setEnv(ctx, 0, nil, project, environments)
}

// personSetEnv is set_env for someone in the agenda: their teams, and their code.
func (b *Bridge) personSetEnv(id int64) func(context.Context, string, []string) string {
	return func(ctx context.Context, project string, environments []string) string {
		p, err := b.Store.PersonByID(id)
		if err != nil || !b.canUseMark(p) {
			return "No access."
		}
		return b.setEnv(ctx, id, &p, project, environments)
	}
}

func (b *Bridge) setEnv(ctx context.Context, id int64, p *store.Person, project string, environments []string) string {
	paste, ok := b.heldPaste(id)
	if !ok {
		return "No pasted variables are waiting (they last 30 minutes). Ask for the .env to be sent again in one message starting with /env."
	}
	targets, err := normTargets(environments)
	if err != nil {
		return err.Error()
	}
	var set *grants.Set
	if p != nil {
		s := b.accessOf(*p)
		set = &s
	}
	t, err := b.resolveEnvTeam(project, set)
	if err != nil {
		return err.Error()
	}
	if p != nil {
		detail := fmt.Sprintf("Vercel: %s en %s/%s (%s)", envNames(paste.vars), t.team, t.project, strings.Join(targets, ", "))
		if ok, _, why := b.askPersonCode(ctx, *p, nil, detail, "variables de Vercel"); !ok {
			return "Not done: " + why
		}
	}
	msg, err := b.applyEnv(ctx, t, targets, paste.vars)
	if err != nil {
		return err.Error()
	}
	b.dropPaste(id)
	who := "Tú"
	if p != nil {
		who = p.Name
		b.Alerts.Send("Variables de Vercel", fmt.Sprintf("%s cambió %s en %s (%s).", p.Name, envNames(paste.vars), t.project, strings.Join(targets, ", ")), false)
	}
	b.Log.Info("vercel env set", "by", who, "project", t.project, "team", t.team, "targets", strings.Join(targets, ","), "keys", envNames(paste.vars))
	return msg + " Offer a redeploy if they need it now."
}

// envListAPI reads a project's variables from Vercel's API. A var, for tests.
var envListAPI = func(ctx context.Context, team, project string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "vercel", "api", "/v9/projects/"+project+"/env", "--scope", team, "--raw")
	projects.Hide(cmd)
	return cmd.Output()
}

// envEntry is one variable as listed: no value field, so values never even load.
type envEntry struct {
	Key       string   `json:"key"`
	Target    []string `json:"target"`
	Type      string   `json:"type"`
	GitBranch string   `json:"gitBranch"`
	UpdatedAt int64    `json:"updatedAt"`
	EditedBy  string   `json:"lastEditedByDisplayName"`
}

// envList lists a project's variables: name, environments, kind, last change.
func (b *Bridge) envList(ctx context.Context, team, project string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := envListAPI(ctx, team, project)
	if err != nil {
		return "", fmt.Errorf("Vercel no respondió para %s/%s", team, project)
	}
	var res struct {
		Envs []envEntry `json:"envs"`
	}
	if i := strings.IndexByte(string(out), '{'); i >= 0 {
		out = out[i:]
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return "", fmt.Errorf("no entendí la respuesta de Vercel para %s", project)
	}
	if len(res.Envs) == 0 {
		return fmt.Sprintf("*%s* no tiene variables en Vercel.", project), nil
	}
	slices.SortFunc(res.Envs, func(a, c envEntry) int { return strings.Compare(a.Key, c.Key) })
	kind := map[string]string{"sensitive": "secreta", "encrypted": "cifrada", "plain": "texto", "system": "del sistema", "secret": "secreta"}
	var sb strings.Builder
	fmt.Fprintf(&sb, "Variables de *%s* (%d), sin valores:\n", project, len(res.Envs))
	for _, e := range res.Envs {
		envs := strings.Join(e.Target, ", ")
		if e.GitBranch != "" {
			envs += " (rama " + e.GitBranch + ")"
		}
		line := fmt.Sprintf("• %s · %s · %s", e.Key, envs, orText(kind[e.Type], e.Type))
		if e.UpdatedAt > 0 {
			line += " · " + time.UnixMilli(e.UpdatedAt).Format("02/01/06 15:04")
			if e.EditedBy != "" {
				line += " por " + e.EditedBy
			}
		}
		sb.WriteString(line + "\n")
	}
	return strings.TrimSpace(sb.String()), nil
}

// EnvNames answers the vercel_env tool for the owner: any project of theirs.
func (b *Bridge) EnvNames(project string) string {
	t, err := b.resolveEnvTeam(project, nil)
	if err != nil {
		return err.Error()
	}
	out, err := b.envList(b.root, t.team, t.project)
	if err != nil {
		return err.Error()
	}
	return out
}

// personEnvNames answers vercel_env for someone in the agenda, with their teams as they are now.
func (b *Bridge) personEnvNames(id int64) func(string) string {
	return func(project string) string {
		p, err := b.Store.PersonByID(id)
		if err != nil || !b.canUseMark(p) {
			return "No access."
		}
		set := b.accessOf(p)
		if !set.Vercel.Any() {
			return "No Vercel access."
		}
		t, err := b.resolveEnvTeam(project, &set)
		if err != nil {
			return err.Error()
		}
		out, err := b.envList(b.root, t.team, t.project)
		if err != nil {
			return err.Error()
		}
		return out
	}
}
