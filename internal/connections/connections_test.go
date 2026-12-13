package connections

import (
	"errors"
	"testing"
)

type fakeSecrets map[string]string

func (f fakeSecrets) Get(n string) (string, error) {
	if v, ok := f[n]; ok {
		return v, nil
	}
	return "", errors.New("missing " + n)
}

func TestBuildPerAccountWithSecrets(t *testing.T) {
	conns := []Connection{
		{Name: "github_personal", Accounts: []string{"personal"}, Type: "http", URL: "https://api.githubcopilot.com/mcp/",
			Headers: map[string]string{"Authorization": "Bearer ${secret:gh_personal}"}},
		{Name: "github_work", Accounts: []string{"work"}, Type: "http", URL: "https://api.githubcopilot.com/mcp/",
			Headers: map[string]string{"Authorization": "Bearer ${secret:gh_work}"}},
		{Name: "railway", Type: "stdio", Command: "npx", Args: []string{"-y", "@railway/mcp-server"},
			Env: map[string]string{"RAILWAY_API_TOKEN": "${secret:railway}"}},
	}
	if err := Validate(conns); err != nil {
		t.Fatal(err)
	}
	secrets := fakeSecrets{"gh_personal": "tok-p", "railway": "tok-r"}
	base := map[string]any{"mark": map[string]any{"type": "http"}}

	servers, warnings := Build(base, conns, "personal", secrets)
	if _, ok := servers["github_work"]; ok {
		t.Fatal("work connection leaked into personal account")
	}
	h := servers["github_personal"].(map[string]any)["headers"].(map[string]string)
	if h["Authorization"] != "Bearer tok-p" {
		t.Fatalf("secret not expanded: %v", h)
	}
	if servers["mark"] == nil || servers["railway"] == nil || len(warnings) != 0 {
		t.Fatalf("servers=%v warnings=%v", servers, warnings)
	}

	servers, warnings = Build(base, conns, "work", secrets)
	if _, ok := servers["github_work"]; ok || len(warnings) != 1 {
		t.Fatalf("missing secret should skip with a warning: %v %v", servers, warnings)
	}
}

func TestValidate(t *testing.T) {
	bad := [][]Connection{
		{{Name: "mark", Type: "http", URL: "x"}},
		{{Name: "a b", Type: "http", URL: "x"}},
		{{Name: "a", Type: "ftp"}},
		{{Name: "a", Type: "stdio"}},
		{{Name: "a", Type: "http", URL: "x"}, {Name: "a", Type: "http", URL: "y"}},
	}
	for i, c := range bad {
		if Validate(c) == nil {
			t.Errorf("case %d accepted", i)
		}
	}
}
