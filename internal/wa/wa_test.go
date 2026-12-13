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
