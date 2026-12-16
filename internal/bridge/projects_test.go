package bridge

import (
	"path/filepath"
	"strings"
	"testing"

	"mark/internal/grants"
	"mark/internal/projects"
)

func TestPersonView(t *testing.T) {
	root := t.TempDir()
	shared := filepath.Join(root, "team")
	owner := grants.Owner{GitHub: "sam", Vercel: "sam"}
	set := grants.Set{Home: filepath.Join(root, "home"), Folders: map[string]string{"team": shared}, CLIs: []string{"gh", "vercel"},
		GitHub: grants.Accounts{Names: []string{"acme"}}, Vercel: grants.Accounts{All: true}}
	view := personView(set, owner)

	p, ok := view(projects.Project{Repo: "acme/shop", Local: []string{filepath.Join(shared, "shop"), filepath.Join(root, "private", "shop")},
		Vercel:  []projects.Vercel{{Team: "acme", Name: "shop"}, {Team: "sam", Name: "shop-copy"}},
		Railway: []projects.Railway{{Project: "Shop", Service: "api"}}})
	if !ok || len(p.Local) != 1 || len(p.Vercel) != 1 || p.Vercel[0].Team != "acme" || p.Railway != nil {
		t.Fatalf("team project: %v %+v", ok, p)
	}
	if _, ok := view(projects.Project{Repo: "sam/blog", Vercel: []projects.Vercel{{Team: "acme", Name: "blog"}}}); ok {
		t.Error("the owner's personal repo must be hidden")
	}
	if _, ok := view(projects.Project{Vercel: []projects.Vercel{{Team: "sam", Name: "notes"}}}); ok {
		t.Error("the owner's personal Vercel must be hidden")
	}
	set.Vercel.Personal = true
	if p, ok := personView(set, owner)(projects.Project{Vercel: []projects.Vercel{{Team: "sam", Name: "notes"}}}); !ok || len(p.Vercel) != 1 {
		t.Error("with the personal Vercel open, it shows")
	}
	if _, ok := personView(set, grants.Owner{})(projects.Project{Repo: "acme/shop"}); ok {
		t.Error("without knowing the owner, repos are hidden")
	}
	// An organization they don't have: hidden unless something else of it is theirs.
	if _, ok := view(projects.Project{Repo: "other/site"}); ok {
		t.Error("another organization's repo must be hidden")
	}
	if p, ok := view(projects.Project{Repo: "other/site", Vercel: []projects.Vercel{{Team: "acme", Name: "site"}}}); !ok || len(p.Vercel) != 1 {
		t.Errorf("its Vercel project in their team still shows: %v %+v", ok, p)
	}
}

func TestGitHubLogin(t *testing.T) {
	h := newTeamHarness(t)
	calls := 0
	old := githubUserID
	githubUserID = func(login string) (string, error) {
		calls++
		if login == "ghost" {
			return "", errNoGitHubUser
		}
		return "42", nil
	}
	defer func() { githubUserID = old }()
	_, _ = h.b.Store.AddPerson("Sam", "525512345678", "")
	if err := h.b.SetGitHub("Sam", "ghost"); err == nil {
		t.Fatal("a user that doesn't exist must be refused")
	}
	if err := h.b.SetGitHub("Sam", "@sam-dev"); err != nil {
		t.Fatal(err)
	}
	p, _ := h.b.Store.PersonByName("Sam")
	if p.GitHub != "sam-dev" {
		t.Fatalf("saved %q", p.GitHub)
	}
	env := h.b.gitAuthor(p.Name, p.GitHub)
	if env[1] != "GIT_AUTHOR_EMAIL=42+sam-dev@users.noreply.github.com" || calls != 2 {
		t.Fatalf("author %v after %d lookups (the id must be remembered)", env, calls)
	}
	if !strings.Contains(h.b.githubLogins(), "Sam = sam-dev") {
		t.Fatalf("owner prompt: %q", h.b.githubLogins())
	}
}
