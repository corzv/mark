package bridge

import (
	"strings"
	"testing"
)

func TestNoteText(t *testing.T) {
	for in, want := range map[string]string{
		"anota comprar eSIM":               "comprar eSIM",
		"Anota: revisar deploy #idea":      "revisar deploy #idea",
		"Anota que tengo que llamar a Sam": "tengo que llamar a Sam",
		"apunta, pagar luz":                "pagar luz",
	} {
		if got, ok := noteText(in); !ok || got != want {
			t.Errorf("%q: got %q %v, want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"anotaciones del proyecto", "anota", "¿qué anotaste ayer?"} {
		if _, ok := noteText(in); ok {
			t.Errorf("%q should go to Claude", in)
		}
	}
}

// "anota …" on WhatsApp is saved by Mark itself; Claude never sees it.
func TestAnotaSavesWithoutClaude(t *testing.T) {
	h := newHarness(t)
	h.b.HandleIncoming(ownerText("anota revisar logs de acordes !urgente"))
	h.waitMsg(t, "📝 Anotado: revisar logs de acordes (urgente)")
	if len(h.run.reqs) != 0 {
		t.Fatal("the note reached Claude")
	}
	notes, err := h.b.Store.Notes(false, 10)
	if err != nil || len(notes) != 1 || !notes[0].Urgent || notes[0].Source != "whatsapp" || !strings.HasPrefix(notes[0].Origin, "anota") {
		t.Fatalf("notes: %+v %v", notes, err)
	}
}
