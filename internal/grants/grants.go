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
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Kind is what a permission opens.
type Kind string

const (
	Files Kind = "files" // read and write a folder and everything in it (Target: its path)
	CLI   Kind = "cli"   // run one CLI (Target: gh, vercel, railway, supabase)
	MCP   Kind = "mcp"   // use an MCP connection (Target: connection name)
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
	case CLI:
		if CLIByKey(t) == nil {
			return g, fmt.Errorf("no conozco el CLI %q", t)
		}
	default:
		return g, fmt.Errorf("permiso inválido %q", s)
	}
	return g, nil
}

// CLIInfo describes a CLI that can be granted.
type CLIInfo struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

// CLIs are the CLIs Mark knows how to judge.
var CLIs = []CLIInfo{
	{"gh", "GitHub CLI"},
	{"vercel", "Vercel CLI"},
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

// Set is one person's permissions, resolved.
type Set struct {
	Home    string            // the person's own working folder (always allowed)
	Folders map[string]string // label (dev/corz) → folder
	CLIs    []string
	Conns   []string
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
		}
	}
	slices.Sort(s.CLIs)
	slices.Sort(s.Conns)
	return s
}

// Empty reports whether the set opens nothing.
func (s Set) Empty() bool { return len(s.Folders) == 0 && len(s.CLIs) == 0 && len(s.Conns) == 0 }

// Tools are the built-in tools the session gets.
func (s Set) Tools() []string {
	var t []string
	if len(s.Folders) > 0 {
		t = append(t, FileTools...)
	}
	if len(s.CLIs) > 0 {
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
		if !s.Inside(path, cwd) {
			return Deny, "fuera de sus carpetas: " + path
		}
		if slices.Contains(readTools, tool) {
			return Pass, ""
		}
		return Ask, ""
	case tool == "Bash":
		if len(s.CLIs) == 0 {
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
	if !slices.Contains(s.CLIs, name) || strings.ContainsAny(words[0], `/\`) {
		return nil, words[0] + " no está entre sus permisos (" + strings.Join(s.CLIs, ", ") + ")"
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

// Owner is who the owner is on each service, to keep their personal things theirs.
type Owner struct {
	GitHub string // gh login
	Vercel string // vercel username
}

// DetectOwner asks the CLIs who is logged in (empty when unknown).
func DetectOwner() Owner {
	run := func(name string, args ...string) string {
		cmd := exec.Command(name, args...)
		hide(cmd)
		out, err := cmd.Output()
		if err != nil {
			return ""
		}
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		return strings.TrimSpace(lines[len(lines)-1])
	}
	return Owner{GitHub: run("gh", "api", "user", "-q", ".login"), Vercel: run("vercel", "whoami")}
}
