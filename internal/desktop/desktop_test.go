package desktop

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSpeakable(t *testing.T) {
	got := speakable("*Listo*. Mira https://x.dev/a\n\n```go\nfmt.Println()\n```\nDe nada.")
	want := "Listo. Mira el enlace (te dejo el código en el chat) De nada."
	if got != want {
		t.Fatalf("got %q", got)
	}
}

func TestOpenRefusesExecutables(t *testing.T) {
	p := filepath.Join(t.TempDir(), "evil.exe")
	os.WriteFile(p, []byte("x"), 0o644)
	if err := Open(p); err == nil {
		t.Fatal("executable opened")
	}
	if err := Open("javascript:alert(1)"); err == nil {
		t.Fatal("non-http URL accepted")
	}
}

func TestParseHotkey(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip()
	}
	keys, err := parseHotkey("Ctrl+Alt+M")
	if err != nil || len(keys) != 3 || keys[2] != 0x4D {
		t.Fatalf("got %v %v", keys, err)
	}
	if k, _ := parseHotkey("f9"); len(k) != 1 || k[0] != 0x78 {
		t.Fatalf("f9 -> %v", k)
	}
	if _, err := parseHotkey("ctrl+banana"); err == nil {
		t.Fatal("bad key accepted")
	}
}

func TestPhantomTranscripts(t *testing.T) {
	for _, s := range []string{"Gracias por ver el video.", "¡Suscríbete!", "Subtítulos realizados por la comunidad de Amara.org", "  "} {
		if !phantom(s) {
			t.Errorf("%q should be ignored", s)
		}
	}
	for _, s := range []string{"Abre el video de YouTube que vimos ayer", "Gracias por ver el video, ahora mándale el resumen a Alex y abre el repo"} {
		if phantom(s) {
			t.Errorf("%q is a real request", s)
		}
	}
}
