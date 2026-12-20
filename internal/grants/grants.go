// Package grants says what someone in the agenda may do through Mark.
//
// The owner gives each person a few permissions (files of a project, a CLI, an MCP
// connection) instead of a role. Every tool call is judged twice against the
// permissions as they are at that moment: by the PreToolUse hook (Scope), which sees
// every call, read-only ones included, and by Mark's approval tool (Decide), which
// sets the level:
//
//   - Free: runs right away (reading, opening a PR, editing a file in the folder).
//   - PersonCode: the person confirms with their own authenticator code (merge,
//     reviews, deploys, releases, workflows).
//   - OwnerOnly: never for them (deleting, renaming, inviting, settings, secrets,
//     anything on the owner's personal repos or Vercel account).
//
// Shell commands are judged by their text: one command of a granted CLI, no
// chaining, pipes, redirections or substitutions. That is a strong filter, not a
// sandbox.
package grants

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Kind is what a permission opens.
type Kind string

const (
	Files  Kind = "files"  // read and write a folder and everything in it (Target: its path)
	CLI    Kind = "cli"    // run one CLI (Target: railway, supabase)
	MCP    Kind = "mcp"    // use an MCP connection (Target: connection name)
	GitHub Kind = "github" // GitHub through gh (Target: an organization, AllAccounts or Personal)
	Vercel Kind = "vercel" // Vercel (Target: a team slug, AllAccounts or Personal)
)

// Targets of GitHub and Vercel permissions besides a name.
const (
	AllAccounts = "*"   // every organization or team, not the owner's personal account
	Personal    = "@me" // the owner's personal account
)

// Grant is one permission.
type Grant struct {
	Kind   Kind   `json:"kind"`
	Target string `json:"target"`
}

func (g Grant) String() string { return string(g.Kind) + ":" + g.Target }

// Parse reads "kind:target".
func Parse(s string) (Grant, error) {
	k, t, ok := strings.Cut(strings.TrimSpace(s), ":")
	g := Grant{Kind: Kind(k), Target: t}
	if !ok || t == "" {
		return g, fmt.Errorf("permiso inválido %q", s)
	}
	switch g.Kind {
	case Files, MCP:
	case GitHub, Vercel:
		if t != AllAccounts && t != Personal && !accountName.MatchString(t) {
			return g, fmt.Errorf("cuenta inválida %q", t)
		}
	case CLI:
		if CLIByKey(t) == nil && legacyCLI(t) == nil {
			return g, fmt.Errorf("no conozco el CLI %q", t)
		}
	default:
		return g, fmt.Errorf("permiso inválido %q", s)
	}
	return g, nil
}

var accountName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// legacyCLI turns the permissions from before organizations and teams
// (cli:gh, cli:vercel, cli:vercel-personal) into the new ones.
func legacyCLI(target string) *Grant {
	switch target {
	case "gh":
		return &Grant{GitHub, AllAccounts}
	case "vercel":
		return &Grant{Vercel, AllAccounts}
	case "vercel-personal":
		return &Grant{Vercel, Personal}
	}
	return nil
}

// Upgrade rewrites legacy permissions; ok reports whether anything changed.
func Upgrade(gs []Grant) (out []Grant, changed bool) {
	for _, g := range gs {
		if g.Kind == CLI {
			if n := legacyCLI(g.Target); n != nil {
				g, changed = *n, true
			}
		}
		if !slices.Contains(out, g) {
			out = append(out, g)
		}
	}
	return out, changed
}

// CLIInfo describes a CLI that can be granted.
type CLIInfo struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

// CLIs are the other CLIs Mark knows how to judge (GitHub and Vercel go by
// organization and team).
var CLIs = []CLIInfo{
	{"railway", "Railway CLI"},
	{"supabase", "Supabase CLI"},
}

// CLIByKey finds a CLI.
func CLIByKey(key string) *CLIInfo {
	for i := range CLIs {
		if CLIs[i].Key == key {
			return &CLIs[i]
		}
	}
	return nil
}

// FileTools are the built-in tools a folder permission enables.
var FileTools = []string{"Read", "Glob", "Grep", "Write", "Edit", "MultiEdit", "NotebookEdit"}

var readTools = []string{"Read", "Glob", "Grep"}

// Accounts are the GitHub organizations or Vercel teams someone may use.
type Accounts struct {
	All      bool     // every one but the owner's personal account
	Personal bool     // the owner's personal account
	Names    []string // these ones
}

// Any reports whether it opens something.
func (a Accounts) Any() bool { return a.All || a.Personal || len(a.Names) > 0 }

func (a *Accounts) add(target string) {
	switch target {
	case AllAccounts:
		a.All = true
	case Personal:
		a.Personal = true
	default:
		if !slices.ContainsFunc(a.Names, func(n string) bool { return strings.EqualFold(n, target) }) {
			a.Names = append(a.Names, target)
		}
	}
}

// Allows reports whether the account name is open; personal says whether it is
// the owner's own.
func (a Accounts) Allows(name string, personal bool) bool {
	if personal {
		return a.Personal
	}
	return a.All || slices.ContainsFunc(a.Names, func(n string) bool { return strings.EqualFold(n, name) })
}

// Describe lists them for people ("todas las organizaciones", "acme, la cuenta personal").
func (a Accounts) Describe(all, personal string) string {
	var parts []string
	if a.All {
		parts = append(parts, all)
	} else {
		parts = append(parts, a.Names...)
	}
	if a.Personal {
		parts = append(parts, personal)
	}
	return strings.Join(parts, ", ")
}

// Set is one person's permissions, resolved.
type Set struct {
	Home    string            // the person's own working folder (always allowed)
	Folders map[string]string // label (dev/acme) → folder
	CLIs    []string          // commands they may run: gh and vercel when they have accounts there
	Conns   []string
	GitHub  Accounts
	Vercel  Accounts
}

// SameDir reports whether two paths name the same folder.
func SameDir(a, b string) bool { return a != "" && b != "" && norm(a) == norm(b) }

// Label names a folder for people: relative to the user's home when inside it.
func Label(dir string) string {
	if home, err := os.UserHomeDir(); err == nil {
		if rel, err := filepath.Rel(home, dir); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(dir)
}

// Resolve turns grants into a Set. folders are the ones the owner may share;
// grants for any other folder are dropped.
func Resolve(gs []Grant, folders []string, home string) Set {
	s := Set{Home: home, Folders: map[string]string{}}
	gs, _ = Upgrade(gs)
	for _, g := range gs {
		switch g.Kind {
		case Files:
			if i := slices.IndexFunc(folders, func(f string) bool { return SameDir(f, g.Target) }); i >= 0 {
				s.Folders[Label(folders[i])] = folders[i]
			}
		case CLI:
			if CLIByKey(g.Target) != nil && !slices.Contains(s.CLIs, g.Target) {
				s.CLIs = append(s.CLIs, g.Target)
			}
		case MCP:
			if !slices.Contains(s.Conns, g.Target) {
				s.Conns = append(s.Conns, g.Target)
			}
		case GitHub:
			s.GitHub.add(g.Target)
		case Vercel:
			s.Vercel.add(g.Target)
		}
	}
	if s.GitHub.Any() {
		s.CLIs = append(s.CLIs, "gh")
	}
	if s.Vercel.Any() {
		s.CLIs = append(s.CLIs, "vercel")
	}
	slices.Sort(s.CLIs)
	slices.Sort(s.Conns)
	slices.Sort(s.GitHub.Names)
	slices.Sort(s.Vercel.Names)
	return s
}

// Empty reports whether the set opens nothing.
func (s Set) Empty() bool { return len(s.Folders) == 0 && len(s.CLIs) == 0 && len(s.Conns) == 0 }

// Commands are what Bash may run: their CLIs, and git when they have folders.
func (s Set) Commands() []string {
	c := slices.Clone(s.CLIs)
	if len(s.Folders) > 0 {
		c = append(c, "git")
	}
	return c
}

// Tools are the built-in tools the session gets.
func (s Set) Tools() []string {
	var t []string
	if len(s.Folders) > 0 {
		t = append(t, FileTools...)
	}
	if len(s.Commands()) > 0 {
		t = append(t, "Bash")
	}
	return t
}

// Dirs are the granted folders, sorted.
func (s Set) Dirs() []string {
	out := make([]string, 0, len(s.Folders))
	for _, d := range s.Folders {
		out = append(out, d)
	}
	slices.Sort(out)
	return out
}

// roots are the folders the person may touch: their own and the granted ones.
func (s Set) roots() []string {
	r := s.Dirs()
	if s.Home != "" {
		r = append(r, s.Home)
	}
	return r
}

// Inside reports whether path (relative to cwd) is in one of the person's folders.
func (s Set) Inside(path, cwd string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	if rest, ok := strings.CutPrefix(path, "~"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			path = home + rest
		}
	}
	if !filepath.IsAbs(path) {
		if cwd == "" {
			return false
		}
		path = filepath.Join(cwd, path)
	}
	p := norm(path)
	for _, r := range s.roots() {
		if under(p, norm(r)) {
			return true
		}
	}
	return false
}

func norm(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	return strings.TrimSuffix(strings.ToLower(filepath.ToSlash(filepath.Clean(p))), "/")
}

func under(p, root string) bool { return p == root || strings.HasPrefix(p, root+"/") }

// Verdict is the hook's answer for one call.
type Verdict int

const (
	Pass Verdict = iota // in scope, nothing else to ask
	Ask                 // in scope; Mark's approval tool sets the level
	Deny                // out of scope
)

// Scope is the hook's judgement: is the call inside what the person was given?
// Reads in their folders pass; anything that changes something goes to Mark's
// approval tool, so its level is applied even when Claude Code wouldn't ask.
func (s Set) Scope(tool string, input map[string]any, cwd string) (Verdict, string) {
	str := func(k string) string { v, _ := input[k].(string); return v }
	switch {
	case strings.HasPrefix(tool, "mcp__"):
		conn, _, _ := strings.Cut(strings.TrimPrefix(tool, "mcp__"), "__")
		if tool == "mcp__mark__find_project" || tool == "mcp__mark__vercel_env" || tool == "mcp__mark__set_env" {
			return Pass, "" // read-only tools of Mark's, filtered for the person
		}
		if conn == "mark" || slices.Contains(s.Conns, conn) {
			return Ask, ""
		}
		return Deny, "la conexión " + conn + " no está entre sus permisos"
	case slices.Contains(FileTools, tool):
		if len(s.Folders) == 0 {
			return Deny, "no tiene permiso de archivos"
		}
		path := ""
		for _, k := range []string{"file_path", "notebook_path", "path"} {
			if v := str(k); v != "" {
				path = v
				break
			}
		}
		if tool == "Glob" || tool == "Grep" {
			if path == "" {
				path = cwd
			}
			if p := str("pattern"); tool == "Glob" && (filepath.IsAbs(p) || strings.HasPrefix(p, "~") || strings.Contains(p, "..")) {
				return Deny, "el patrón sale de sus carpetas"
			}
		}
		if slices.Contains(readTools, tool) && s.sessionOutput(path) {
			return Pass, "" // a long result Claude Code saved for this session
		}
		if !s.Inside(path, cwd) {
			return Deny, "fuera de sus carpetas: " + path
		}
		if slices.Contains(readTools, tool) {
			return Pass, ""
		}
		return Ask, ""
	case tool == "Bash":
		if len(s.Commands()) == 0 {
			return Deny, "no tiene permiso de terminal"
		}
		if _, reason := s.Command(str("command"), cwd); reason != "" {
			return Deny, reason
		}
		return Ask, ""
	}
	return Deny, "herramienta fuera de sus permisos: " + tool
}

// Command checks that cmd is one plain command of a granted CLI (or a cd into one
// of the person's folders) run from one of their folders, and returns its words.
func (s Set) Command(cmd, cwd string) ([]string, string) {
	words, err := Split(cmd)
	if err != nil {
		return nil, err.Error()
	}
	if len(words) == 0 {
		return nil, "comando vacío"
	}
	if cwd != "" && !s.Inside(cwd, "") {
		return nil, "la terminal está fuera de sus carpetas"
	}
	if words[0] == "cd" {
		if len(words) == 2 && s.Inside(words[1], cwd) {
			return words, ""
		}
		return nil, "solo puede entrar a sus carpetas"
	}
	name := strings.TrimSuffix(strings.ToLower(filepath.Base(words[0])), ".exe")
	if cmds := s.Commands(); !slices.Contains(cmds, name) || strings.ContainsAny(words[0], `/\`) {
		return nil, words[0] + " no está entre sus permisos (" + strings.Join(cmds, ", ") + ")"
	}
	words[0] = name
	// Paths in the arguments (files to upload, bodies from a file) must be theirs.
	for _, w := range words[1:] {
		for _, c := range pathCandidates(w) {
			if s.Inside(c, cwd) {
				continue
			}
			abs := c
			if !filepath.IsAbs(abs) && cwd != "" {
				abs = filepath.Join(cwd, abs)
			}
			if strings.HasPrefix(c, "~") || filepath.IsAbs(c) || exists(abs) {
				return nil, "el comando usa un archivo fuera de sus carpetas: " + c
			}
		}
	}
	return words, ""
}

// sessionOutput reports whether path is a long tool result Claude Code saved for
// a session of this person: <config>/projects/<their folder, encoded>/<session>/tool-results/…
func (s Set) sessionOutput(path string) bool {
	if s.Home == "" || !filepath.IsAbs(path) || strings.Contains(path, "..") {
		return false
	}
	enc := strings.Map(func(r rune) rune {
		if r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			return r
		}
		return '-'
	}, filepath.Clean(s.Home))
	p := strings.ToLower(filepath.ToSlash(filepath.Clean(path)))
	i := strings.Index(p, "/projects/"+strings.ToLower(enc)+"/")
	return i >= 0 && strings.Contains(p[i:], "/tool-results/")
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// pathCandidates are the parts of a word that may name a file: the word, what
// follows = and a leading @ (gh -F body=@file).
func pathCandidates(w string) []string {
	var out []string
	for _, c := range []string{w, afterEq(w)} {
		c = strings.TrimPrefix(c, "@")
		if c == "" || strings.HasPrefix(c, "-") {
			continue
		}
		if strings.ContainsAny(c, `/\`) || strings.HasPrefix(c, "~") || strings.HasPrefix(c, ".") {
			out = append(out, c)
		}
	}
	return out
}

func afterEq(w string) string {
	if _, v, ok := strings.Cut(w, "="); ok {
		return v
	}
	return ""
}

// Split breaks a shell command into words. Anything that could run a second
// command or touch other files is refused: ; & | < > newlines, backticks and $
// (outside single quotes).
func Split(cmd string) ([]string, error) {
	var words []string
	var cur strings.Builder
	inWord := false
	quote := rune(0)
	for _, r := range cmd {
		switch {
		case quote == '\'':
			if r == '\'' {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case quote == '"':
			switch r {
			case '"':
				quote = 0
			case '`', '$':
				return nil, fmt.Errorf("el comando no puede usar %c", r)
			default:
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, inWord = r, true
		case r == ' ' || r == '\t':
			if inWord {
				words = append(words, cur.String())
				cur.Reset()
				inWord = false
			}
		case strings.ContainsRune(";&|<>`$\n\r(){}\\", r):
			return nil, fmt.Errorf("el comando no puede usar %q: un solo comando, sin encadenar ni redirigir", r)
		default:
			cur.WriteRune(r)
			inWord = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("comillas sin cerrar")
	}
	if inWord {
		words = append(words, cur.String())
	}
	return words, nil
}

// Owner is who the owner is on each service, to keep their personal things
// theirs, and the organizations and teams they can share.
type Owner struct {
	GitHub string       // gh login
	Vercel string       // vercel username
	Orgs   []string     // GitHub organizations
	Teams  []VercelTeam // Vercel teams, the personal one included
}

// VercelTeam is one Vercel team.
type VercelTeam struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
	Plan string `json:"plan,omitempty"` // hobby is a personal account
}

// PersonalTeam reports whether a Vercel scope is the owner's own account: their
// username, or a Hobby team (Hobby is only for personal accounts, whatever its
// slug is called).
func (o Owner) PersonalTeam(slug string) bool {
	u := strings.ToLower(o.Vercel)
	slug = strings.ToLower(slug)
	if u != "" && (slug == u || slug == u+"s-projects" || slug == u+"-projects") {
		return true
	}
	for _, t := range o.Teams {
		if strings.ToLower(t.Slug) == slug && strings.EqualFold(t.Plan, "hobby") {
			return true
		}
	}
	return false
}

// TeamSlug finds a team's slug by its id (or returns the slug it was given).
func (o Owner) TeamSlug(idOrSlug string) string {
	for _, t := range o.Teams {
		if t.ID == idOrSlug || strings.EqualFold(t.Slug, idOrSlug) {
			return t.Slug
		}
	}
	return ""
}

// SharedTeams are the Vercel teams that aren't the owner's own.
func (o Owner) SharedTeams() []VercelTeam {
	var out []VercelTeam
	for _, t := range o.Teams {
		if !o.PersonalTeam(t.Slug) {
			out = append(out, t)
		}
	}
	return out
}

// DetectOwner asks the CLIs who is logged in and what they belong to (empty when unknown).
func DetectOwner() Owner {
	run := func(name string, args ...string) string {
		cmd := exec.Command(name, args...)
		hide(cmd)
		out, err := cmd.Output()
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(out))
	}
	last := func(s string) string {
		lines := strings.Split(s, "\n")
		return strings.TrimSpace(lines[len(lines)-1])
	}
	o := Owner{GitHub: last(run("gh", "api", "user", "-q", ".login")), Vercel: last(run("vercel", "whoami"))}
	for _, l := range strings.Split(run("gh", "org", "list", "--limit", "100"), "\n") {
		if l = strings.TrimSpace(l); accountName.MatchString(l) {
			o.Orgs = append(o.Orgs, l)
		}
	}
	slices.SortFunc(o.Orgs, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	raw := run("vercel", "teams", "ls", "--json")
	if i := strings.Index(raw, "{"); i >= 0 {
		var teams struct {
			Teams []VercelTeam `json:"teams"`
		}
		if json.Unmarshal([]byte(raw[i:]), &teams) == nil {
			o.Teams = teams.Teams
		}
	}
	return o
}
