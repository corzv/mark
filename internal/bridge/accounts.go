package bridge

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"mark/internal/grants"
	"mark/internal/projects"
)

// teamLabel names a Vercel team the way people see it: "Acme Inc (acme)" when
// its name and slug differ.
func teamLabel(o grants.Owner, slug string) string {
	for _, t := range o.Teams {
		if strings.EqualFold(t.Slug, slug) && t.Name != "" && !strings.EqualFold(t.Name, t.Slug) {
			return t.Name + " (" + t.Slug + ")"
		}
	}
	return slug
}

// accountsES describes GitHub or Vercel access in Spanish, for people.
func accountsES(a grants.Accounts, vercel bool, o grants.Owner, owner string) string {
	var parts []string
	switch {
	case a.All && vercel:
		parts = append(parts, "todos los equipos de "+owner)
	case a.All:
		parts = append(parts, "todas las organizaciones de "+owner)
	default:
		for _, n := range a.Names {
			if vercel {
				n = teamLabel(o, n)
			}
			parts = append(parts, n)
		}
	}
	if a.Personal {
		parts = append(parts, "la cuenta personal de "+owner)
	}
	return strings.Join(parts, ", ")
}

// accountsEN describes them to Claude.
func accountsEN(a grants.Accounts, vercel bool, o grants.Owner) string {
	kind, all := "organizations", "every GitHub organization of the owner"
	if vercel {
		kind, all = "teams", "every Vercel team of the owner"
	}
	var parts []string
	if a.All {
		parts = append(parts, all)
	} else if len(a.Names) > 0 {
		names := make([]string, len(a.Names))
		for i, n := range a.Names {
			names[i] = n
			if vercel {
				names[i] = teamLabel(o, n)
			}
		}
		parts = append(parts, kind+" "+strings.Join(names, ", "))
	}
	if a.Personal {
		parts = append(parts, "the owner's personal account")
	}
	if !a.Personal {
		return strings.Join(parts, " and ") + " (not the owner's personal account)"
	}
	return strings.Join(parts, " and ")
}

// commandRule is how Bash runs for people.
func commandRule(cli string) string {
	return fmt.Sprintf("through the Bash tool: one plain %s command per call, no chaining, pipes, redirections or $(...)", cli)
}

// errNoGitHubUser: GitHub says there is no such user.
var errNoGitHubUser = errors.New("no such GitHub user")

// githubUserID asks GitHub for a user's numeric id (a var, for tests).
var githubUserID = func(login string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := projects.Exec(ctx, "gh", "api", "users/"+login, "-q", ".id")
	var ee *exec.ExitError
	if errors.As(err, &ee) && strings.Contains(string(ee.Stderr), "Not Found") {
		return "", errNoGitHubUser
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// githubID is a user's id, remembered once found ("" when unknown).
func (b *Bridge) githubID(login string) (string, error) {
	key := "github-id:" + strings.ToLower(login)
	if id, _ := b.Store.Get(key); id != "" {
		return id, nil
	}
	id, err := githubUserID(login)
	if err != nil {
		return "", err
	}
	if id != "" {
		_ = b.Store.Set(key, id)
	}
	return id, nil
}

// gitAuthor signs the commits made in the person's session as theirs, with the
// address GitHub ties to their profile (the push still goes through the owner's
// GitHub session).
func (b *Bridge) gitAuthor(name, login string) []string {
	email := "mark@users.noreply.github.com"
	if login != "" {
		email = login + "@users.noreply.github.com"
		if id, _ := b.githubID(login); id != "" {
			email = id + "+" + login + "@users.noreply.github.com"
		}
	}
	return []string{"GIT_AUTHOR_NAME=" + name, "GIT_AUTHOR_EMAIL=" + email}
}
