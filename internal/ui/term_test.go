package ui

import (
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
