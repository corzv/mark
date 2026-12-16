package projects

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fakeRun(t *testing.T) Run {
	pages := map[string]string{
		"vercel teams ls --json": `Vercel CLI 1.0
{"teams":[{"slug":"acme"},{"slug":"sam"}]}`,
		"vercel api /v9/projects?limit=100 --scope acme --raw": `{"projects":[
 {"name":"shop","link":{"type":"github","org":"acme","repo":"shop","productionBranch":"staging"},"autoAssignCustomDomains":true,
  "gitProviderOptions":{"createDeployments":"disabled"},"targets":{"production":{"alias":["shop.acme.dev"]}}},
 {"name":"app","link":{"type":"github","org":"acme","repo":"core","productionBranch":"main"},"rootDirectory":"web","autoAssignCustomDomains":false}
],"pagination":{"next":1700}}`,
		"vercel api /v9/projects?until=1700 --scope acme --raw": `{"projects":[{"name":"landing"}],"pagination":{"next":null}}`,
		"vercel api /v9/projects?limit=100 --scope sam --raw":   `{"projects":[{"name":"blog","link":{"type":"github","org":"sam","repo":"blog","productionBranch":"main"}}],"pagination":{"next":null}}`,
		"railway list --json": `[{"id":"p-1","name":"Api"}]`,
	}
	return func(_ context.Context, name string, args ...string) ([]byte, error) {
		key := name + " " + strings.Join(args, " ")
		if name == "railway" && len(args) > 0 && args[0] == "api" {
			if !strings.Contains(args[1], `"p-1"`) {
				t.Errorf("railway query %q", args[1])
			}
			return []byte(`{"data":{"project":{"name":"Api","environments":{"edges":[{"node":{"id":"e1","name":"production"}}]},
"services":{"edges":[{"node":{"name":"api","repoTriggers":{"edges":[{"node":{"repository":"acme/core","branch":"main","checkSuites":true,"environmentId":"e1"}}]}}}]}}}}`), nil
		}
		if out, ok := pages[key]; ok {
			return []byte(out), nil
		}
		return nil, fmt.Errorf("unexpected %q", key)
	}
}

func TestBuildAndFind(t *testing.T) {
	root := t.TempDir()
	core := filepath.Join(root, "core")
	if err := os.MkdirAll(filepath.Join(core, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(core, ".git", "config"), []byte("[core]\n\tbare = false\n[remote \"origin\"]\n\turl = git@github.com:acme/core.git\n"), 0o600)

	ix := Build(context.Background(), fakeRun(t), []string{root})
	if len(ix.Problems) != 0 {
		t.Fatalf("problems: %v", ix.Problems)
	}
	if len(ix.Projects) != 4 { // acme/core, acme/shop, sam/blog, landing
		t.Fatalf("projects: %+v", ix.Projects)
	}
	got := ix.Find("api", nil) // the Railway project name leads to the repo
	for _, want := range []string{"GitHub acme/core", "local folder: " + core, "Vercel acme/app (root web): production = branch main",
		"STAGED", "Railway Api/api (production): deploys on pushes to main, after GitHub checks pass"} {
		if !strings.Contains(got, want) {
			t.Errorf("find api: missing %q in\n%s", want, got)
		}
	}
	shop := ix.Find("shop", nil)
	if !strings.Contains(shop, "Git pushes do NOT deploy") || !strings.Contains(shop, "fresh checkout of staging") || !strings.Contains(shop, "goes live by itself") {
		t.Errorf("find shop:\n%s", shop)
	}
	if got := ix.Find("nothing-like-this", nil); !strings.Contains(got, "No project matches") {
		t.Errorf("no match: %s", got)
	}
	hide := func(p Project) (Project, bool) { return p, !strings.HasPrefix(p.Repo, "sam/") }
	if got := ix.Find("blog", hide); strings.Contains(got, "sam/blog") {
		t.Errorf("the filter must hide it: %s", got)
	}

	path := filepath.Join(root, "projects.json")
	if err := ix.Save(path); err != nil {
		t.Fatal(err)
	}
	back, err := Load(path)
	if err != nil || len(back.Projects) != 4 {
		t.Fatalf("load: %v %+v", err, back)
	}
}
