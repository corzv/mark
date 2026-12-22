package term

import (
	"bytes"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// modes follows the modes a program turns on in the terminal (bracketed paste,
// application keys, mouse, the alternate screen, the kitty keyboard). A viewer
// that attaches later only gets the last part of the output: without the modes
// set before it, arrows, pastes and clicks would reach the program wrong.
type modes struct {
	private map[int]bool // DEC private modes that are not at their default
	kitty   []int        // pushed kitty keyboard flags
	keypad  bool         // application keypad (ESC =)
	carry   []byte       // a sequence cut by the end of the last read
}

// defaultOn are the modes a terminal starts with.
var defaultOn = map[int]bool{7: true, 25: true}

// followed are the modes worth giving back; others (synchronized output, a
// column switch) would do harm out of their moment.
var followed = map[int]bool{1: true, 7: true, 9: true, 12: true, 25: true, 45: true, 47: true, 66: true, 1000: true, 1002: true, 1003: true, 1004: true,
	1005: true, 1006: true, 1007: true, 1015: true, 1016: true, 1047: true, 1049: true, 2004: true, 2031: true, 9001: true}

func (m *modes) on(mode int) bool {
	v, set := m.private[mode]
	if !set {
		return defaultOn[mode]
	}
	return v
}

func (m *modes) set(mode int, on bool) {
	if !followed[mode] {
		return
	}
	if m.private == nil {
		m.private = map[int]bool{}
	}
	if on == defaultOn[mode] {
		delete(m.private, mode)
	} else {
		m.private[mode] = on
	}
}

func (m *modes) reset() { m.private, m.kitty, m.keypad = nil, nil, false }

// feed reads output, in order.
func (m *modes) feed(data []byte) {
	buf := data
	if len(m.carry) > 0 {
		buf = append(m.carry, data...)
		m.carry = nil
	}
	for {
		i := bytes.IndexByte(buf, 0x1b)
		if i < 0 {
			return
		}
		buf = buf[i:]
		if len(buf) < 2 {
			break
		}
		switch buf[1] {
		case 'c':
			m.reset()
		case '=':
			m.keypad = true
		case '>':
			m.keypad = false
		case '[':
			j := 2
			for j < len(buf) && buf[j] >= 0x20 && buf[j] < 0x40 {
				j++
			}
			if j == len(buf) {
				if j < 128 {
					m.carry = append([]byte(nil), buf...)
				}
				return
			}
			m.csi(string(buf[2:j]), buf[j])
			buf = buf[j:]
			continue
		}
		buf = buf[1:]
	}
	m.carry = append([]byte(nil), buf...)
}

func (m *modes) csi(args string, final byte) {
	switch {
	case (final == 'h' || final == 'l') && strings.HasPrefix(args, "?"):
		for _, p := range strings.Split(args[1:], ";") {
			if n, err := strconv.Atoi(p); err == nil {
				m.set(n, final == 'h')
			}
		}
	case final == 'p' && args == "!": // soft reset
		m.reset()
	case final == 'u' && strings.HasPrefix(args, ">"):
		n, _ := strconv.Atoi(args[1:])
		if m.kitty = append(m.kitty, n); len(m.kitty) > 16 {
			m.kitty = m.kitty[1:]
		}
	case final == 'u' && strings.HasPrefix(args, "<"):
		n, _ := strconv.Atoi(args[1:])
		m.kitty = m.kitty[:max(0, len(m.kitty)-max(n, 1))]
	}
}

// sequence turns a fresh terminal's modes into these.
func (m *modes) sequence() []byte {
	var keys []int
	for k := range m.private {
		keys = append(keys, k)
	}
	// The alternate screen first: it keeps modes of its own.
	alt := func(k int) bool { return k == 47 || k == 1047 || k == 1049 }
	sort.Slice(keys, func(i, j int) bool {
		if alt(keys[i]) != alt(keys[j]) {
			return alt(keys[i])
		}
		return keys[i] < keys[j]
	})
	var b bytes.Buffer
	for _, k := range keys {
		end := 'l'
		if m.private[k] {
			end = 'h'
		}
		fmt.Fprintf(&b, "\x1b[?%d%c", k, end)
	}
	for _, f := range m.kitty {
		fmt.Fprintf(&b, "\x1b[>%du", f)
	}
	if m.keypad {
		b.WriteString("\x1b=")
	}
	return b.Bytes()
}

// plain takes out of the output what Mark's own copy of the screen would
// misread: it knows the classic sequences only, and takes the kitty keyboard's
// "CSI > 1 u" for "go back to the saved position".
type plain struct{ carry []byte }

func (p *plain) filter(data []byte) []byte {
	buf := data
	if len(p.carry) > 0 {
		buf = append(p.carry, data...)
		p.carry = nil
	}
	out := make([]byte, 0, len(buf))
	for {
		i := bytes.IndexByte(buf, 0x1b)
		if i < 0 {
			return append(out, buf...)
		}
		out, buf = append(out, buf[:i]...), buf[i:]
		end := -1 // where the sequence ends; -1: not here yet
		drop := false
		switch {
		case len(buf) < 2:
		case buf[1] == 'P' || buf[1] == '_' || buf[1] == '^': // a string, up to ESC \
			drop = true
			if j := bytes.Index(buf, []byte("\x1b\\")); j >= 0 {
				end = j + 2
			}
		case buf[1] == '[':
			for j := 2; j < len(buf); j++ {
				if c := buf[j]; c >= 0x40 || c < 0x20 {
					end = j + 1
					drop = c == 'u' && buf[2] == '?' || buf[2] >= '<' && buf[2] <= '>' || j > 2 && buf[j-1] >= 0x20 && buf[j-1] < 0x30
					break
				}
			}
		default:
			end = 2
		}
		if end < 0 {
			if len(buf) < 64<<10 { // the rest comes in the next read
				p.carry = append([]byte(nil), buf...)
			}
			return out
		}
		if !drop {
			out = append(out, buf[:end]...)
		}
		buf = buf[end:]
	}
}
