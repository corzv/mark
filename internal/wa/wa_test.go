package wa

import "testing"

func TestCanonicalPhone(t *testing.T) {
	cases := map[string]string{
		"5215512345678": "525512345678",
		"525512345678":  "525512345678",
		"5491112345678": "541112345678",
		"14155550100":   "14155550100",
	}
	for in, want := range cases {
		if got := canonicalPhone(in); got != want {
			t.Errorf("%s: got %s want %s", in, got, want)
		}
	}
}

func TestSendAs(t *testing.T) {
	cases := []struct {
		mime, path string
		want       mediaKind
	}{
		{"image/png", "a.png", asImage},
		{"image/jpeg", "a.jpg", asImage},
		{"image/webp", "a.webp", asDocument},
		{"image/gif", "a.gif", asDocument},
		{"image/svg+xml", "a.svg", asDocument},
		{"audio/ogg", "note.ogg", asVoice},
		{"application/pdf", "a.pdf", asDocument},
	}
	for _, c := range cases {
		if got := sendAs(c.mime, c.path); got != c.want {
			t.Errorf("%s: got %d want %d", c.path, got, c.want)
		}
	}
}
