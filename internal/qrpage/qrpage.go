// Package qrpage shows QR codes on screen as a self-refreshing local HTML page, so
// linking WhatsApp or the authenticator doesn't depend on a terminal.
package qrpage

import (
	"fmt"
	"html"
	"os"
	"path/filepath"

	"rsc.io/qr"
)

// Page is one QR page on disk (name.png + name.html in dir).
type Page struct {
	dir, name, title string
}

// New prepares a page; nothing is written until Show or Done.
func New(dir, name, title string) *Page { return &Page{dir: dir, name: name, title: title} }

// HTMLPath is the file to open in a browser.
func (p *Page) HTMLPath() string { return filepath.Join(p.dir, p.name+".html") }

// Show renders text as a QR with instructions; the page reloads every 2 s, so
// rotating codes (WhatsApp) stay current.
func (p *Page) Show(text, instructions string) error {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return err
	}
	code.Scale = 8
	if err := os.MkdirAll(p.dir, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(p.dir, p.name+".png"), code.PNG(), 0o600); err != nil {
		return err
	}
	return p.write(fmt.Sprintf(`<img src="%s.png?%d" alt="QR"><p>%s</p>`,
		p.name, os.Getpid()^int(len(text)), html.EscapeString(instructions)), true)
}

// Done replaces the QR with a final message and stops refreshing.
func (p *Page) Done(message string) error {
	_ = os.Remove(filepath.Join(p.dir, p.name+".png"))
	return p.write("<h2>"+html.EscapeString(message)+"</h2><p>Ya puedes cerrar esta pestaña.</p>", false)
}

func (p *Page) write(body string, refresh bool) error {
	meta := ""
	if refresh {
		meta = `<meta http-equiv="refresh" content="2">`
	}
	page := fmt.Sprintf(`<!DOCTYPE html><html lang="es"><head><meta charset="utf-8">%s<title>%s</title>
<style>body{font-family:system-ui,sans-serif;background:#111;color:#eee;display:flex;flex-direction:column;align-items:center;justify-content:center;min-height:100vh;margin:0}
img{background:#fff;padding:16px;border-radius:12px;image-rendering:pixelated}p{max-width:28rem;text-align:center;line-height:1.5}</style>
</head><body><h1>%s</h1>%s</body></html>`, meta, html.EscapeString(p.title), html.EscapeString(p.title), body)
	return os.WriteFile(p.HTMLPath(), []byte(page), 0o600)
}
