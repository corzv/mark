package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func post(h http.HandlerFunc, body any) *httptest.ResponseRecorder {
	b, _ := json.Marshal(body)
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest("POST", "/", bytes.NewReader(b)))
	return rec
}

func get(h http.HandlerFunc, q url.Values) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest("GET", "/?"+q.Encode(), nil))
	return rec
}

// A page keeps the stamp as it came: it must save again and again, and still
// notice someone else's change.
func TestSaveKeepsTheStampExact(t *testing.T) {
	s, p := &Server{}, filepath.Join(t.TempDir(), "a.txt")
	os.WriteFile(p, []byte("one"), 0o644)
	var f struct{ MTime string }
	json.Unmarshal(get(s.fsRead, url.Values{"path": {p}}).Body.Bytes(), &f)
	for i := 0; i < 5; i++ {
		rec := post(s.fsWrite, map[string]any{"path": p, "content": "v" + strconv.Itoa(i), "mtime": f.MTime})
		if rec.Code != 200 {
			t.Fatalf("save %d: %d %s", i, rec.Code, rec.Body)
		}
		json.Unmarshal(rec.Body.Bytes(), &f)
	}
	os.Chtimes(p, time.Now(), time.Now().Add(time.Second))
	if rec := post(s.fsWrite, map[string]any{"path": p, "content": "x", "mtime": f.MTime}); rec.Code != http.StatusConflict {
		t.Fatalf("someone else's change went unnoticed: %d", rec.Code)
	}
}

func TestOpenWithAnApp(t *testing.T) {
	dir := t.TempDir()
	exe, js := filepath.Join(dir, "my editor.exe"), filepath.Join(dir, "a b.js")
	os.WriteFile(exe, []byte("MZ"), 0o644)
	os.WriteFile(js, []byte("1"), 0o644)
	var ran []string
	s := &Server{dataDir: dir, OpenApp: func(a []string) error { ran = a; return nil }, OpenLocal: func(string) error { t.Error("ran in the default app"); return nil }}
	if rec := post(s.savePrefs, Prefs{Custom: []CustomApp{{ID: "custom:1", Label: "Mine", Exe: js}}}); rec.Code != 400 {
		t.Fatalf("a script passed for a program: %d", rec.Code)
	}
	if rec := post(s.savePrefs, Prefs{Openers: map[string]string{"js": "custom:1"}, Custom: []CustomApp{{ID: "custom:1", Label: "Mine", Exe: exe}}}); rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if p := ReadPrefs(dir); p.Openers["js"] != "custom:1" || p.Editor != "mark" || p.Browser != "system" {
		t.Fatalf("%+v", p)
	}
	if rec := post(s.open, Target{Target: js, With: "custom:1"}); rec.Code != 200 || len(ran) != 2 || ran[0] != exe || ran[1] != js {
		t.Fatalf("%d %q", rec.Code, ran)
	}
	for _, bad := range []Target{{Target: js}, {Target: js, With: "system"}, {Target: js, With: "nope"}, {Target: "file:///c:/x"}, {Target: "javascript:1"}} {
		if rec := post(s.open, bad); rec.Code != 403 {
			t.Errorf("%+v: %d", bad, rec.Code)
		}
	}
}

func TestEditorsTakeTheLine(t *testing.T) {
	for style, want := range map[string]string{"goto": "--goto f.go:7:1", "colon": "f.go:7:1", "jetbrains": "--line 7 --column 1 f.go", "npp": "-n7 -c1 f.go", "": "f.go"} {
		if got := strings.Join(App{style: style}.args("f.go", 7, 0), " "); got != want {
			t.Errorf("%s: %q", style, got)
		}
	}
}

func TestPreviewServesOnlyMedia(t *testing.T) {
	s, dir := &Server{}, t.TempDir()
	for name, code := range map[string]int{"a.png": 200, "a.svg": 200, "a.html": 415, "a.js": 415, "a": 415} {
		p := filepath.Join(dir, name)
		os.WriteFile(p, []byte("<svg/>"), 0o644)
		rec := get(s.fsRaw, url.Values{"path": {p}})
		if rec.Code != code {
			t.Errorf("%s: %d", name, rec.Code)
		}
		if name == "a.svg" && !strings.Contains(rec.Header().Get("Content-Security-Policy"), "sandbox") {
			t.Error("a drawing may run scripts")
		}
	}
}

func TestDroppedFileKeepsItsNameOnly(t *testing.T) {
	s := &Server{dataDir: t.TempDir()}
	rec := httptest.NewRecorder()
	s.fsDrop(rec, httptest.NewRequest("POST", "/?name="+url.QueryEscape(`..\..\a:b.png`), strings.NewReader("img")))
	var out struct{ Path string }
	json.Unmarshal(rec.Body.Bytes(), &out)
	b, err := os.ReadFile(out.Path)
	if err != nil || string(b) != "img" || !strings.HasPrefix(out.Path, filepath.Join(s.dataDir, "run", "dropped")) {
		t.Fatalf("%q %v", out.Path, err)
	}
}

func TestGrepBothWays(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "node_modules"), 0o755)
	os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n\tñ := Needle()\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "bin"), []byte("needle\x00"), 0o644)
	os.WriteFile(filepath.Join(dir, "node_modules", "x.js"), []byte("needle"), 0o644)
	hits := grepWalk(context.Background(), dir, "needle")
	if len(hits) != 1 || hits[0].Line != 2 || hits[0].Col != 7 || hits[0].Text != "ñ := Needle()" {
		t.Fatalf("%+v", hits)
	}
	if h := grepWalk(context.Background(), dir, "NEEDLE"); len(h) != 0 {
		t.Fatalf("case ignored: %+v", h)
	}
	if rec := get((&Server{}).fsGrep, url.Values{"root": {dir}, "q": {"Needle("}}); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"rel":"a.go"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestAppsOnThisPC(t *testing.T) {
	for _, a := range Apps() {
		t.Log(a.ID, a.Label, a.Exe)
		if _, err := os.Stat(a.Exe); err != nil {
			t.Error(err)
		}
	}
}
