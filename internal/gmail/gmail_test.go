package gmail

import (
	"encoding/base64"
	"strings"
	"testing"
)

func enc(s string) string {
	return strings.TrimRight(base64.URLEncoding.EncodeToString([]byte(s)), "=")
}

func TestWalkPrefersPlainAndListsAttachments(t *testing.T) {
	p := part{MimeType: "multipart/mixed", Parts: []part{
		{MimeType: "multipart/alternative", Parts: []part{
			{MimeType: "text/plain", Body: struct {
				Data string `json:"data"`
				Size int    `json:"size"`
			}{Data: enc("Hola ñandú")}},
			{MimeType: "text/html", Body: struct {
				Data string `json:"data"`
				Size int    `json:"size"`
			}{Data: enc("<p>Hola</p>")}},
		}},
		{MimeType: "application/pdf", Filename: "factura.pdf"},
	}}
	plain, h, att := walk(p)
	if plain != "Hola ñandú" || h != "<p>Hola</p>" || len(att) != 1 || att[0] != "factura.pdf" {
		t.Fatalf("plain=%q html=%q att=%v", plain, h, att)
	}
}

func TestStripHTML(t *testing.T) {
	got := stripHTML("<style>x{}</style><p>Hola&nbsp;<b>Ana</b></p><p>Adiós</p>")
	if !strings.Contains(got, "Hola Ana") || !strings.Contains(got, "Adiós") || strings.Contains(got, "x{}") {
		t.Fatalf("got %q", got)
	}
}
