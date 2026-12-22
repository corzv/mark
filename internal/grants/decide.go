package grants

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"mark/internal/access"
)

// Level is how a call in scope is handled.
type Level int

const (
	Free       Level = iota // runs right away
	PersonCode              // the person confirms with their authenticator code
	OwnerOnly               // only the owner may; refused
)

func (l Level) String() string {
	switch l {
	case Free:
		return "libre"
	case PersonCode:
		return "con su código"
	}
	return "solo el dueño"
}

// Decision is the level of one call and why.
type Decision struct {
	Level  Level
	Reason string
}

func free(r string) Decision  { return Decision{Free, r} }
func code(r string) Decision  { return Decision{PersonCode, r} }
func owner(r string) Decision { return Decision{OwnerOnly, r} }

// Env tells whose things a command touches.
type Env struct {
	Owner Owner
	// RepoOf returns "owner/repo" of the git repository at dir ("" if none).
	RepoOf func(dir string) string
	// VercelTeamOf reads .vercel/project.json at dir (or above): the id of the
	// team the linked project belongs to ("" when unknown).
	VercelTeamOf func(dir string) string
}

// DefaultEnv reads repositories and Vercel projects from disk.
func DefaultEnv(o Owner) Env { return Env{Owner: o, RepoOf: gitRepo, VercelTeamOf: vercelTeam} }

// Decide sets the level of a call the hook already let through.
func (s Set) Decide(tool string, input map[string]any, cwd string, effect access.Effect, env Env) Decision {
	if v, reason := s.Scope(tool, input, cwd); v == Deny {
		return owner(reason)
	}
	switch {
	case strings.HasPrefix(tool, "mcp__"):
		return DecideMCP(tool, effect)
	case tool == "Bash":
		cmd, _ := input["command"].(string)
		return s.DecideCommand(cmd, cwd, env)
	}
	return free("archivos de su carpeta")
}

var ownerOnlyVerbs = map[string]bool{"delete": true, "remove": true, "drop": true, "destroy": true, "purge": true, "revoke": true,
	"transfer": true, "ban": true, "erase": true, "wipe": true, "truncate": true, "invite": true, "rename": true}

// DecideMCP judges an MCP tool by what it does.
func DecideMCP(tool string, effect access.Effect) Decision {
	for _, w := range access.Words(access.ToolName(tool)) {
		if ownerOnlyVerbs[w] {
			return owner("borrar, renombrar o invitar solo lo hace el dueño")
		}
	}
	if effect == access.Critical {
		return code("acción sensible")
	}
	return free("uso normal")
}

// DecideCommand judges one CLI command.
func (s Set) DecideCommand(cmd, cwd string, env Env) Decision {
	words, reason := s.Command(cmd, cwd)
	if reason != "" {
		return owner(reason)
	}
	args := words[1:]
	switch words[0] {
	case "cd":
		return free("cambiar de carpeta")
	case "gh":
		return decideGH(args, cwd, env, s.GitHub)
	case "vercel":
		return decideVercel(args, cwd, env, s.Vercel)
	case "git":
		return s.decideGit(args, cwd)
	case "railway":
		return decideRailway(args)
	}
	return decideGeneric(words[0], args)
}

// flagValue finds --name value, --name=value or -s value.
func flagValue(args []string, long, short string) (string, bool) {
	for i, a := range args {
		if v, ok := strings.CutPrefix(a, long+"="); ok {
			return v, true
		}
		if (a == long || (short != "" && a == short)) && i+1 < len(args) {
			return args[i+1], true
		}
		if short != "" && len(a) > len(short) && strings.HasPrefix(a, short) && !strings.HasPrefix(a, "--") {
			return a[len(short):], true
		}
	}
	return "", false
}

func hasFlag(args []string, names ...string) bool {
	for _, a := range args {
		for _, n := range names {
			if a == n || strings.HasPrefix(a, n+"=") {
				return true
			}
		}
	}
	return false
}

func ownerOf(repo string) string {
	o, _, _ := strings.Cut(strings.Trim(repo, "/"), "/")
	return strings.ToLower(o)
}

var ghActions = map[string]map[string]Level{
	"pr": {"list": Free, "view": Free, "status": Free, "diff": Free, "checks": Free, "create": Free, "comment": Free,
		"edit": Free, "close": Free, "reopen": Free, "checkout": Free, "ready": Free, "lock": Free, "unlock": Free,
		"merge": PersonCode, "review": PersonCode, "update-branch": PersonCode, "revert": PersonCode},
	"issue": {"list": Free, "view": Free, "status": Free, "create": Free, "comment": Free, "edit": Free, "close": Free,
		"reopen": Free, "develop": Free, "pin": Free, "unpin": Free, "lock": Free, "unlock": Free},
	"release":  {"list": Free, "view": Free, "download": Free, "create": PersonCode, "edit": PersonCode, "upload": PersonCode},
	"run":      {"list": Free, "view": Free, "watch": Free, "download": Free, "rerun": PersonCode, "cancel": PersonCode},
	"workflow": {"list": Free, "view": Free, "run": PersonCode, "enable": PersonCode, "disable": PersonCode},
	"label":    {"list": Free, "create": Free, "edit": Free, "clone": Free},
	"repo":     {"view": Free, "clone": Free, "list": Free, "set-default": Free, "create": PersonCode, "sync": PersonCode},
}

var ghReasons = map[Level]string{Free: "uso normal de GitHub", PersonCode: "merge, revisión, release o workflow", OwnerOnly: ""}

func decideGH(args []string, cwd string, env Env, acc Accounts) Decision {
	if len(args) == 0 || args[0] == "help" || args[0] == "--version" || args[0] == "--help" {
		return free("ayuda")
	}
	if env.Owner.GitHub == "" {
		return owner("no sé cuál es la cuenta personal de GitHub del dueño (gh no tiene sesión)")
	}
	me := strings.ToLower(env.Owner.GitHub)
	// allowed is "" when the organization (or the owner's personal account) is open.
	allowed := func(org string) string {
		org = strings.ToLower(org)
		personal := org == me
		if acc.Allows(org, personal) {
			return ""
		}
		if personal {
			return "los repos personales de " + env.Owner.GitHub + " no están entre sus permisos"
		}
		return "la organización " + org + " no está entre sus permisos (tiene: " + acc.Describe("todas las organizaciones", "la cuenta personal") + ")"
	}
	group := args[0]
	switch group {
	case "api":
		return decideGHAPI(args[1:], allowed)
	case "org":
		if len(args) > 1 && args[1] == "list" {
			return free("ver las organizaciones")
		}
		return owner("gh org solo para listar: gh org list")
	case "search":
		// Searching everything would show repositories they don't have.
		o, ok := flagValue(args, "--owner", "")
		if !ok {
			return owner("busca dentro de una organización: gh search " + strings.Join(args[1:min(len(args), 2)], "") + " … --owner ORG")
		}
		if r := allowed(o); r != "" {
			return owner(r)
		}
		return free("buscar en una organización")
	}
	acts, ok := ghActions[group]
	if !ok {
		return owner("gh " + group + " solo lo usa el dueño")
	}
	if len(args) < 2 || strings.HasPrefix(args[1], "-") {
		return owner("escribe el comando completo: gh " + group + " ACCIÓN")
	}
	action := args[1]
	lv, ok := acts[action]
	if !ok {
		return owner("gh " + group + " " + action + " solo lo hace el dueño")
	}
	// Whose repository is it?
	repo, _ := flagValue(args, "--repo", "-R")
	if group == "repo" {
		pos := ""
		if len(args) > 2 && !strings.HasPrefix(args[2], "-") {
			pos = args[2]
		}
		switch action {
		case "list":
			if pos == "" {
				return owner("di de qué organización: gh repo list ORG")
			}
			if r := allowed(pos); r != "" {
				return owner(r)
			}
			return free("listar repos de una organización")
		case "create":
			if !strings.Contains(pos, "/") {
				return owner("los repos se crean en una organización: gh repo create ORG/NOMBRE")
			}
			repo = pos
		default:
			if strings.Contains(pos, "/") {
				repo = pos
			}
		}
	}
	if repo == "" && env.RepoOf != nil {
		repo = env.RepoOf(cwd)
	}
	if repo == "" {
		return owner("indica el repositorio con -R ORG/REPO")
	}
	if r := allowed(ownerOf(repo)); r != "" {
		return owner(r)
	}
	return Decision{lv, ghReasons[lv]}
}

var (
	apiRepo      = regexp.MustCompile(`^(repos|orgs)/([^/]+)(/[^/]+)?(/.*)?$`)
	apiOwnerOnly = regexp.MustCompile(`/(collaborators|invitations|members|memberships|teams|hooks|keys|secrets|variables|transfer|environments|rulesets|protection)(/|$)`)
	apiCode      = regexp.MustCompile(`/(merge|reviews|releases|dispatches|deployments|rerun|cancel|git/refs|contents|merges)(/|$)`)
	apiFreeWrite = regexp.MustCompile(`/(issues|comments|labels|pulls)(/\d+)?(/comments|/labels)?$`)
)

func decideGHAPI(args []string, allowed func(org string) string) Decision {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return owner("gh api necesita una ruta")
	}
	path := strings.TrimPrefix(args[0], "/")
	if path == "graphql" {
		return owner("gh api graphql solo lo usa el dueño")
	}
	m := apiRepo.FindStringSubmatch(path)
	if m == nil {
		return owner("gh api solo para rutas repos/… u orgs/…")
	}
	if r := allowed(m[2]); r != "" {
		return owner(r)
	}
	method, ok := flagValue(args, "--method", "-X")
	if !ok {
		method = "GET"
		if hasFlag(args, "-f", "-F", "--field", "--raw-field", "--input") {
			method = "POST"
		}
	}
	method = strings.ToUpper(method)
	switch {
	case method == "GET":
		return free("consulta")
	case method == "DELETE", apiOwnerOnly.MatchString(path), m[1] == "orgs" && m[4] == "", m[1] == "repos" && m[4] == "" && method != "GET":
		return owner("borrar, invitar o cambiar ajustes solo lo hace el dueño")
	case apiCode.MatchString(path):
		return code("merge, revisión, release o deploy")
	case method == "POST" && apiFreeWrite.MatchString(path):
		return free("issue, PR o comentario")
	}
	return code("cambio por la API de GitHub")
}

var vercelFree = map[string]bool{"ls": true, "list": true, "inspect": true, "logs": true, "whoami": true, "help": true}

func decideVercel(args []string, cwd string, env Env, acc Accounts) Decision {
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			if !strings.Contains(a, "=") && slices.Contains([]string{"--scope", "-S", "--team", "-T", "--token", "-t", "--cwd", "-A", "--local-config", "-e", "--env", "-b", "--build-env", "-m", "--meta", "--target", "--archive", "--regions"}, a) {
				i++ // skip its value
			}
			continue
		}
		pos = append(pos, a)
	}
	if hasFlag(args, "--version", "-v", "--help", "-h") && len(pos) == 0 {
		return free("ayuda")
	}
	if hasFlag(args, "--cwd") {
		return owner("usa la carpeta actual en vez de --cwd")
	}
	sub := "deploy"
	if len(pos) > 0 {
		sub = pos[0]
	}
	var lv Level
	switch {
	case vercelFree[sub]:
		lv = Free
	case sub == "env":
		// vercel env ls shows plain-text values: the vercel_env tool lists names only.
		return owner("las variables se ven con la herramienta vercel_env (nombres y fechas, sin valores) y se cambian con /env por WhatsApp")
	case (sub == "project" || sub == "projects" || sub == "domains" || sub == "domain" || sub == "alias" || sub == "aliases") &&
		len(pos) > 1 && (pos[1] == "ls" || pos[1] == "list"):
		lv = Free
	case (sub == "teams" || sub == "team") && len(pos) > 1 && (pos[1] == "ls" || pos[1] == "list"):
		return free("ver los equipos")
	case sub == "deploy" || sub == "redeploy" || sub == "promote" || sub == "rollback" || (sub == "alias" && len(pos) > 1 && pos[1] == "set"):
		lv = PersonCode
	default:
		return owner("vercel " + sub + " solo lo hace el dueño")
	}
	// Which team? --scope, or the project linked in the folder.
	slug := ""
	if scope, ok := flagValue(args, "--scope", "-S"); ok {
		slug = scope
	} else if team, ok := flagValue(args, "--team", "-T"); ok {
		slug = team
	} else {
		id := ""
		if env.VercelTeamOf != nil {
			id = env.VercelTeamOf(cwd)
		}
		if id == "" {
			return owner("indica el equipo con --scope EQUIPO (vercel teams ls muestra cuáles hay), o entra con cd a la carpeta de un proyecto ya vinculado")
		}
		if slug = env.Owner.TeamSlug(id); slug == "" {
			return owner("no reconozco el equipo de este proyecto; indícalo con --scope EQUIPO")
		}
	}
	if s := env.Owner.TeamSlug(slug); s != "" {
		slug = s
	}
	if env.Owner.Vercel == "" {
		return owner("no sé cuál es la cuenta personal de Vercel del dueño")
	}
	personal := env.Owner.PersonalTeam(slug)
	if !acc.Allows(slug, personal) {
		if personal {
			return owner("la cuenta personal de Vercel del dueño no está entre sus permisos")
		}
		return owner("el equipo " + slug + " de Vercel no está entre sus permisos (tiene: " + acc.Describe("todos los equipos", "la cuenta personal") + ")")
	}
	if lv == PersonCode {
		return code("deploy")
	}
	return free("consulta de Vercel")
}

var (
	genericDeny = map[string]bool{"run": true, "shell": true, "connect": true, "ssh": true, "login": true, "logout": true,
		"link": true, "unlink": true, "init": true, "secrets": true, "env": true, "variables": true, "variable": true,
		"vars": true, "delete": true, "remove": true, "rm": true, "reset": true, "drop": true, "destroy": true,
		"down": true, "open": true, "dev": true, "start": true, "stop": true, "domain": true, "domains": true}
	genericFree = map[string]bool{"status": true, "list": true, "ls": true, "logs": true, "whoami": true, "help": true,
		"version": true, "projects": true, "inspect": true}
)

// railwayApprove is the one GraphQL call people may make: Railway's CLI has no
// command to approve a deploy that waits for approval (NEEDS_APPROVAL).
var railwayApprove = regexp.MustCompile(`^\s*mutation\s*(\w+\s*)?\{\s*deploymentApprove\s*\(\s*id\s*:\s*"[\w-]+"\s*\)\s*\}\s*$`)

func decideRailway(args []string) Decision {
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			if !strings.Contains(a, "=") && slices.Contains([]string{"-s", "--service", "-e", "--environment", "-p", "--project",
				"--limit", "-m", "--message", "-w", "--workspace", "--commit", "--name", "-f", "--file", "--var", "--raw-var",
				"--variables", "--operation-name", "-n", "--lines", "--since", "--until", "--filter", "-d", "--deployment"}, a) {
				i++ // skip its value
			}
			continue
		}
		pos = append(pos, a)
	}
	if len(pos) == 0 {
		return decideGeneric("railway", args)
	}
	sub := strings.ToLower(pos[0])
	if sub == "deployment" || sub == "deployments" {
		if len(pos) < 2 {
			return owner("escribe el comando completo: railway deployment list|up|redeploy")
		}
		sub = strings.ToLower(pos[1])
		if sub == "ls" || sub == "list" {
			return free("ver los deploys")
		}
		pos = pos[1:]
	}
	switch sub {
	case "api":
		if len(pos) > 1 && (pos[1] == "search" || pos[1] == "describe" || pos[1] == "schema") {
			return free("ver el esquema de la API")
		}
		if len(pos) == 2 && !hasFlag(args, "-f", "--file", "--variables", "--var", "--raw-var") && railwayApprove.MatchString(pos[1]) {
			return code("aprobar un deploy")
		}
		return owner(`railway api solo para aprobar un deploy: railway api 'mutation { deploymentApprove(id: "ID") }'`)
	case "up", "deploy", "redeploy", "restart":
		if hasFlag(args, "--new", "-w", "--workspace", "--name") {
			return owner("crear proyectos en Railway solo lo hace el dueño")
		}
		return code("deploy")
	case "metrics":
		return free("consulta")
	case "logs", "log":
		// Reading a deploy's logs, by its id or not, changes nothing.
		return free("ver logs")
	}
	return decideGeneric("railway", args)
}

func decideGeneric(cli string, args []string) Decision {
	var pos []string
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			pos = append(pos, strings.ToLower(a))
		}
	}
	if len(pos) == 0 {
		if hasFlag(args, "--version", "-v", "--help", "-h") {
			return free("ayuda")
		}
		return owner("escribe el comando completo: " + cli + " ACCIÓN")
	}
	for _, w := range pos[:min(len(pos), 3)] {
		if genericDeny[w] {
			return owner(cli + " " + w + " solo lo hace el dueño")
		}
	}
	if genericFree[pos[0]] && (len(pos) == 1 || pos[1] == "list" || pos[1] == "ls") {
		return free("consulta")
	}
	return code("cambio con " + cli)
}

// gitRepo reads origin's owner/repo from the repository at dir.
func gitRepo(dir string) string {
	if dir == "" {
		return ""
	}
	cmd := exec.Command("git", "-C", dir, "remote", "get-url", "origin")
	hide(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return RepoFromURL(strings.TrimSpace(string(out)))
}

var githubURL = regexp.MustCompile(`github\.com[:/]+([^/]+)/([^/]+?)(\.git)?/?$`)

// RepoFromURL turns a GitHub remote URL into owner/repo.
func RepoFromURL(u string) string {
	m := githubURL.FindStringSubmatch(u)
	if m == nil {
		return ""
	}
	return m[1] + "/" + m[2]
}

// vercelTeam reads the project link Vercel leaves in .vercel/project.json, up the tree.
func vercelTeam(dir string) string {
	for d := dir; d != "" && d != filepath.Dir(d); d = filepath.Dir(d) {
		raw, err := os.ReadFile(filepath.Join(d, ".vercel", "project.json"))
		if err != nil {
			continue
		}
		var p struct {
			OrgID string `json:"orgId"`
		}
		if json.Unmarshal(raw, &p) != nil {
			return ""
		}
		return p.OrgID
	}
	return ""
}
