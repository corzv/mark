package grants

import (
	"slices"
	"strings"
)

// git comes with folder permissions. In the owner's folders it only reads: those
// are the owner's working copies, and switching branches or committing there
// would get in their way. To change code, the person works in a clone of their
// own (gh repo clone into their working folder), where they may commit and push
// a branch, and open a PR with gh.

var gitRead = map[string]bool{"status": true, "diff": true, "log": true, "show": true, "blame": true, "ls-files": true,
	"rev-parse": true, "grep": true, "shortlog": true, "describe": true, "help": true, "version": true, "--version": true}

var gitWork = map[string]bool{"add": true, "commit": true, "switch": true, "checkout": true, "restore": true, "stash": true,
	"fetch": true, "pull": true, "push": true, "branch": true, "merge": true, "rebase": true, "cherry-pick": true,
	"revert": true, "mv": true, "rm": true, "reset": true, "tag": true, "clean": true}

// protectedBranches go to production or are shared: changes reach them by PR.
var protectedBranches = []string{"main", "master", "staging", "production", "prod", "develop", "dev", "release"}

func (s Set) decideGit(args []string, cwd string) Decision {
	if len(args) == 0 {
		return owner("escribe el comando completo: git ACCIÓN")
	}
	if strings.HasPrefix(args[0], "-") && args[0] != "--version" {
		return owner("usa cd para cambiar de carpeta en vez de opciones de git (-C, -c…)")
	}
	sub := args[0]
	rest := args[1:]
	pos := positional(rest)
	listing := func() bool { // branch, tag, remote, stash without changing anything
		switch sub {
		case "branch", "tag":
			return len(pos) == 0 && !hasFlag(rest, "-d", "-D", "--delete", "-m", "-M", "--move", "-c", "-C", "--copy", "-f", "--force", "-u", "--set-upstream-to", "--unset-upstream", "--edit-description")
		case "remote":
			return len(pos) == 0 || pos[0] == "get-url" || pos[0] == "show"
		case "stash":
			return len(pos) > 0 && (pos[0] == "list" || pos[0] == "show")
		}
		return false
	}
	if gitRead[sub] || listing() {
		return free("git, solo lectura")
	}
	if !gitWork[sub] {
		return owner("git " + sub + " solo lo hace el dueño")
	}
	inWork := s.Home != "" && cwd != "" && under(norm(cwd), norm(s.Home))
	if !inWork {
		return owner("en las carpetas del dueño git solo lee; para cambiar código clona el repo en tu carpeta de trabajo (" + s.Home + "): gh repo clone ORG/REPO, y trabaja ahí")
	}
	if sub == "push" {
		if hasFlag(rest, "-f", "--force", "--force-with-lease", "--force-if-includes", "-d", "--delete", "--mirror", "--all", "--tags", "--prune") ||
			slices.ContainsFunc(rest, func(a string) bool { return strings.HasPrefix(a, "+") }) {
			return owner("push forzado o borrando ramas: solo el dueño")
		}
		if len(pos) < 2 {
			return owner("indica la rama: git push origin RAMA")
		}
		for _, ref := range pos[1:] {
			dst := ref
			if _, d, ok := strings.Cut(ref, ":"); ok {
				dst = d
			}
			dst = strings.TrimPrefix(dst, "refs/heads/")
			if dst == "" || dst == "HEAD" {
				return owner("indica la rama: git push origin RAMA")
			}
			if slices.Contains(protectedBranches, strings.ToLower(dst)) {
				return owner("a " + dst + " se llega con una PR: sube tu rama y abre la PR con gh pr create")
			}
		}
		return free("subir su rama")
	}
	return free("git en su copia")
}

// positional are the arguments that aren't flags.
func positional(args []string) []string {
	var out []string
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			out = append(out, a)
		}
	}
	return out
}
