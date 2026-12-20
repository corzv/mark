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
