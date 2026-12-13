package voice

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func TestCleanTranscript(t *testing.T) {
	if got := cleanTranscript(" Hola.\n[BLANK_AUDIO]\n  ¿Qué tal?\n"); got != "Hola. ¿Qué tal?" {
		t.Fatalf("got %q", got)
	}
}

// TestSmokeRoundTrip speaks a sentence with edge-tts as a WhatsApp voice note and
// transcribes it back with whisper.cpp. Opt-in:
//
//	MARK_VOICE=1 MARK_WHISPER_CLI=... MARK_WHISPER_MODEL=... go test ./internal/voice -v
func TestSmokeRoundTrip(t *testing.T) {
	if os.Getenv("MARK_VOICE") != "1" {
		t.Skip("set MARK_VOICE=1 (plus MARK_WHISPER_CLI and MARK_WHISPER_MODEL)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	sp, err := NewSpeaker("python", "es-MX-DaliaNeural", "")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	ogg, err := sp.SynthesizeVoiceNote(ctx, "Hola Mark, revisa los correos de hoy y hazme un resumen corto.")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(ogg)
	t.Logf("tts: %s in %s", ogg, time.Since(start).Round(time.Millisecond))

	tr, err := NewTranscriber(os.Getenv("MARK_WHISPER_CLI"), os.Getenv("MARK_WHISPER_MODEL"), "es", "")
	if err != nil || tr == nil {
		t.Fatalf("transcriber: %v", err)
	}
	start = time.Now()
	text, err := tr.Transcribe(ctx, ogg)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("stt: %q in %s", text, time.Since(start).Round(time.Millisecond))
	low := strings.ToLower(text)
	if !strings.Contains(low, "correo") || !strings.Contains(low, "resumen") {
		t.Fatalf("unexpected transcript %q", text)
	}
}
