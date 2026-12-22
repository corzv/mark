package term

import (
	"strings"

	"github.com/hinshun/vt10x"
)

// mirror is a copy of what a console shows, for when no window draws it: Mark
// reads it (WhatsApp's /pantalla) and says from it where the cursor is.
type mirror struct {
	screen     vt10x.Terminal
	cols, rows int
	partial    []byte // the start of a UTF-8 rune the screen has not taken yet
	plain      plain  // what the copy can read
}

func newMirror(cols, rows int) *mirror {
	return &mirror{screen: newScreen(cols, rows), cols: cols, rows: rows}
}

// safely runs f; a sequence the copy chokes on resets it instead of taking the
// terminal down. It reports whether it went well.
func (m *mirror) safely(f func()) (ok bool) {
	defer func() {
		if recover() != nil {
			m.screen, m.partial, ok = newScreen(m.cols, m.rows), nil, false
		}
	}()
	f()
	return true
}

func (m *mirror) feed(data []byte) bool {
	return m.safely(func() {
		buf := append(m.partial, m.plain.filter(data)...)
		n, _ := m.screen.Write(buf)
		m.partial = append([]byte(nil), buf[n:]...)
		if len(m.partial) > 8 {
			m.partial = nil
		}
	})
}

func (m *mirror) resize(cols, rows int) {
	m.cols, m.rows = cols, rows
	m.safely(func() { m.screen.Resize(cols, rows) })
}

func (m *mirror) String() (out string) {
	m.safely(func() { out = m.screen.String() })
	return out
}

// cursor is where the cursor is, from 1.
func (m *mirror) cursor() (row, col int) {
	c := m.screen.Cursor()
	return c.Y + 1, c.X + 1
}

// line is what the cursor's row shows before the cursor.
func (m *mirror) line() string {
	row, col := m.cursor()
	rows := strings.Split(m.String(), "\n")
	if row > len(rows) {
		return ""
	}
	r := []rune(rows[row-1])
	return string(r[:min(col-1, len(r))])
}
