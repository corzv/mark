package ui

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestFuzzyPrefersFileName(t *testing.T) {
	a, okA := fuzzy("internal/term/term.go", "termgo")
	b, okB := fuzzy("internal/bridge/media.go", "termgo")
	if !okA || !okB || a <= b {
		t.Fatalf("term.go %d vs media.go %d", a, b)
	}
	if _, ok := fuzzy("readme.md", "xyz"); ok {
		t.Fatal("matched missing letters")
	}
}

func TestResolvePrintedPaths(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "src", "a.go")
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte("x"), 0o644)
	for in, line := range map[string]int{"src/a.go:12:3": 12, "./src/a.go:7": 7, `src\a.go(9,2)`: 9, "src/a.go": 0} {
		got, l, _, ok := resolvePrinted(in, dir)
		if !ok || got != p || l != line {
			t.Errorf("%s: %q line %d ok %v", in, got, l, ok)
		}
	}
}

func TestOpenFilesButNotPrograms(t *testing.T) {
	dir := t.TempDir()
	img, exe := filepath.Join(dir, "foto.png"), filepath.Join(dir, "setup.exe")
	os.WriteFile(img, []byte{0x89, 'P', 'N', 'G'}, 0o644)
	os.WriteFile(exe, []byte("MZ"), 0o644)
	var opened []string
	rec := func(target string) error { opened = append(opened, target); return nil }
	s := &Server{Open: rec, OpenLocal: rec}
	call := func(target string) int {
		body, _ := json.Marshal(map[string]string{"target": target})
		rec := httptest.NewRecorder()
		s.open(rec, httptest.NewRequest("POST", "/api/open", bytes.NewReader(body)))
		return rec.Code
	}
	if c := call(img); c != 200 {
		t.Fatalf("image: %d", c)
	}
	if c := call(exe); c != 403 {
		t.Fatalf("exe: %d", c)
	}
	if c := call("https://example.com"); c != 200 {
		t.Fatalf("link: %d", c)
	}
	if len(opened) != 2 || opened[0] != img {
		t.Fatal(opened)
	}
}

func TestExplorerKeepsHomeAndRoots(t *testing.T) {
	home, _ := os.UserHomeDir()
	for _, p := range []string{home, filepath.Dir(home), filepath.VolumeName(home) + string(filepath.Separator)} {
		if !protected(filepath.Clean(p)) {
			t.Errorf("%s may be deleted", p)
		}
	}
	if protected(filepath.Join(home, "dev")) {
		t.Error("a folder in home is protected")
	}
}

func TestRenameStaysInItsFolder(t *testing.T) {
	dir := t.TempDir()
	from := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(from, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &Server{}
	try := func(name string) int {
		body, _ := json.Marshal(map[string]string{"path": from, "name": name})
		rec := httptest.NewRecorder()
		s.fsRename(rec, httptest.NewRequest("POST", "/api/fs/rename", bytes.NewReader(body)))
		return rec.Code
	}
	for _, bad := range []string{`..\b.txt`, "x/b.txt", "..", ""} {
		if c := try(bad); c != 400 {
			t.Errorf("%q: %d", bad, c)
		}
	}
	if c := try("b.txt"); c != 200 {
		t.Fatalf("rename: %d", c)
	}
	if _, err := os.Stat(filepath.Join(dir, "b.txt")); err != nil {
		t.Fatal(err)
	}
}

func TestShellHistoryForSuggestions(t *testing.T) {
	p := filepath.Join(t.TempDir(), "h.txt")
	body := "git status\r\nnpm run dev\r\nGet-ChildItem `\r\n  -Recurse\r\n__MarkRedraw\r\ngit status\r\nUse-ClaudeAccount work ''\r\ngo test ./...\r\n"
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	got := shellHistory(p, 10)
	want := []string{"npm run dev", "git status", "go test ./..."}
	if len(got) != len(want) {
		t.Fatalf("got %q", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
}
