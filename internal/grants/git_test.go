package grants

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGit(t *testing.T) {
	s, root := testSet(t)
	proj := filepath.Join(root, "dev")
	work := filepath.Join(s.Home, "web")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	env := Env{Owner: Owner{GitHub: "me"}}
	in := func(dir string, cases map[string]Level) {
		t.Helper()
		for c, want := range cases {
			if d := s.DecideCommand(c, dir, env); d.Level != want {
				t.Errorf("%s in %s: got %v (%s), want %v", c, filepath.Base(dir), d.Level, d.Reason, want)
			}
		}
	}
	// The owner's folders: reading only.
	in(proj, map[string]Level{"git status": Free, "git log --oneline -5": Free, "git diff HEAD~1": Free, "git branch": Free,
		"git branch -a": Free, "git remote -v": Free, "git switch -c feat": OwnerOnly, "git commit -m x": OwnerOnly,
		"git checkout main": OwnerOnly, "git push origin feat": OwnerOnly, "git -C ../x status": OwnerOnly, "git config user.name x": OwnerOnly})
	// Their own clone: normal work, but no force and nothing straight to production.
	in(work, map[string]Level{"git switch -c feat": Free, "git add .": Free, "git commit -m x": Free, "git push -u origin feat": Free,
		"git push origin HEAD:feat": Free, "git push origin main": OwnerOnly, "git push origin feat:staging": OwnerOnly,
		"git push": OwnerOnly, "git push -f origin feat": OwnerOnly, "git push origin +feat": OwnerOnly,
		"git push origin --delete feat": OwnerOnly, "git remote add x y": OwnerOnly, "git config core.hooksPath x": OwnerOnly})
}

func TestSessionOutput(t *testing.T) {
	s := Set{Home: `C:\Users\sam\.mark\people\2`, Folders: map[string]string{"dev": `C:\dev`}}
	ok := `C:/Users/sam/.claude/projects/C--Users-sam--mark-people-2/0b1c/tool-results/toolu_1.txt`
	if v, why := s.Scope("Grep", map[string]any{"pattern": "x", "path": ok}, `C:\dev`); v != Pass {
		t.Errorf("own tool result: %v %s", v, why)
	}
	for _, bad := range []string{
		`C:/Users/sam/.claude/projects/C--Users-sam--mark-people-3/0b1c/tool-results/toolu_1.txt`,
		`C:/Users/sam/.claude/projects/C--Users-sam--mark-people-2/0b1c/other.jsonl`,
		`C:/Users/sam/.claude/projects/C--Users-sam--mark-people-2/../x/tool-results/a`,
	} {
		if v, _ := s.Scope("Read", map[string]any{"file_path": bad}, `C:\dev`); v != Deny {
			t.Errorf("%s must be refused", bad)
		}
	}
	if v, _ := s.Scope("Write", map[string]any{"file_path": ok}, `C:\dev`); v != Deny {
		t.Error("tool results are read-only")
	}
}
