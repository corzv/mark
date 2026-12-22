package term

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// The terminals' consoles live in a small process of their own, the host
// (`mark terminals`), so that Mark can restart, or be replaced by a newer
// build, while what runs in them goes on. The host only owns consoles: it knows
// nothing of shells, blocks or WhatsApp. Mark keeps with each one a note (meta)
// that the host hands back when Mark returns.
//
// The host ends when its last terminal closes, or when no Mark has come back
// for orphanTime. A host started by an older Mark keeps serving newer ones, so
// the protocol below only grows; hostProto changes when it can't.
//
// Mark talks to it on 127.0.0.1, with a token kept in Mark's data folder. A
// connection starts with a line of JSON each way (hostReq, hostRep). Creating
// or attaching to a terminal then turns it into that terminal's stream: frames
// of a type byte, a length (4 bytes, big endian) and the data.
const (
	hostProto  = 1
	hostFile   = "terminals.json" // in run/: where the host listens
	orphanTime = 30 * time.Minute
	maxFrame   = 16 << 20

	frameOutput = 'o' // host → Mark: what the console printed
	frameExit   = 'x' // host → Mark: the program ended, with this code
	frameInput  = 'i' // Mark → host: keys
	frameResize = 'r' // Mark → host: {cols, rows}
	frameMeta   = 'm' // Mark → host: the note to keep
	frameKill   = 'k' // Mark → host: close it
)

type hostInfo struct {
	Addr  string `json:"addr"`
	Token string `json:"token"`
	PID   int    `json:"pid"`
	Proto int    `json:"proto"`
}

type hostReq struct {
	Token string   `json:"token"`
	Op    string   `json:"op"` // list | create | attach | quit
	ID    string   `json:"id,omitempty"`
	Argv  []string `json:"argv,omitempty"`
	Dir   string   `json:"dir,omitempty"`
	Env   []string `json:"env,omitempty"`
	Cols  int      `json:"cols,omitempty"`
	Rows  int      `json:"rows,omitempty"`
	Prev  []byte   `json:"prev,omitempty"`
	Meta  []byte   `json:"meta,omitempty"`
}

type hostRep struct {
	Err     string     `json:"err,omitempty"`
	Terms   []hostView `json:"terms,omitempty"`
	Backlog []byte     `json:"backlog,omitempty"`
	Prev    []byte     `json:"prev,omitempty"`
}

type hostView struct {
	ID     string `json:"id"`
	PID    int    `json:"pid"`
	Cols   int    `json:"cols"`
	Rows   int    `json:"rows"`
	Exited bool   `json:"exited,omitempty"`
	Code   int    `json:"code,omitempty"`
	Meta   []byte `json:"meta,omitempty"`
}

type host struct {
	dataDir string
	token   string
	log     *slog.Logger

	mu    sync.Mutex
	terms map[string]*hosted
	conns int
	quit  func()
	quiet time.Time // since when no Mark is connected
}

// hosted is a console the host owns.
type hosted struct {
	h       *host
	p       pty
	outMu   sync.Mutex // held while output, or the backlog, goes out: they never mix
	mu      sync.Mutex
	view    hostView
	prev    []byte
	backlog []byte
	modes   modes // what programs turned on where the backlog starts
	screen  *mirror
	greeted bool
	asked   bool // the console waits to know where its cursor is
	conn    net.Conn
}

// Serve runs the host until its last terminal closes. dataDir is Mark's.
func Serve(ctx context.Context, dataDir string, log *slog.Logger) error {
	return serveHost(ctx, dataDir, log, orphanTime)
}

func serveHost(ctx context.Context, dataDir string, log *slog.Logger, orphan time.Duration) error {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer ln.Close()
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return err
	}
	h := &host{dataDir: dataDir, token: hex.EncodeToString(buf), log: log, terms: map[string]*hosted{}, quiet: time.Now()}
	raw, _ := json.Marshal(hostInfo{Addr: ln.Addr().String(), Token: h.token, PID: os.Getpid(), Proto: hostProto})
	path := filepath.Join(dataDir, "run", hostFile)
	tell := func() error {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(path+".tmp", raw, 0o600); err != nil {
			return err
		}
		return os.Rename(path+".tmp", path)
	}
	if err := tell(); err != nil {
		return err
	}
	defer func() { // unless another host took over
		if b, err := os.ReadFile(path); err == nil && bytes.Equal(b, raw) {
			_ = os.Remove(path)
		}
	}()
	h.quit = sync.OnceFunc(func() { ln.Close() })
	go func() {
		defer h.quit()
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(min(time.Second, orphan/4)):
			}
			// Without this file the next Mark would not find its terminals, and
			// would open others: if it goes, it is written again.
			if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
				log.Warn("the terminals' address was gone; written again", "err", tell())
			}
			h.mu.Lock()
			n, conns, quiet := len(h.terms), h.conns, time.Since(h.quiet)
			h.mu.Unlock()
			if conns == 0 && (n == 0 && quiet > min(10*time.Second, orphan) || quiet > orphan) {
				log.Info("terminal host ends", "terminals", n)
				return
			}
		}
	}()
	log.Info("terminal host listening", "pid", os.Getpid())
	for {
		c, err := ln.Accept()
		if err != nil {
			break
		}
		go h.serve(c)
	}
	h.mu.Lock()
	all := h.terms
	h.terms = map[string]*hosted{}
	h.mu.Unlock()
	for _, t := range all {
		_ = t.p.Close()
	}
	return nil
}

func (h *host) serve(c net.Conn) {
	defer c.Close()
	r := bufio.NewReaderSize(c, 64<<10)
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	line, err := readLine(r)
	var req hostReq
	if err != nil || json.Unmarshal(line, &req) != nil || subtle.ConstantTimeCompare([]byte(req.Token), []byte(h.token)) != 1 {
		return
	}
	_ = c.SetReadDeadline(time.Time{})
	h.mu.Lock()
	h.conns++
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		h.conns--
		h.quiet = time.Now()
		h.mu.Unlock()
	}()
	switch req.Op {
	case "list":
		var rep hostRep
		h.mu.Lock()
		for _, t := range h.terms {
			t.mu.Lock()
			rep.Terms = append(rep.Terms, t.view)
			t.mu.Unlock()
		}
		h.mu.Unlock()
		_ = writeLine(c, rep)
	case "quit":
		h.quit()
		_ = writeLine(c, hostRep{})
	case "create":
		t, err := h.create(req)
		if err != nil {
			_ = writeLine(c, hostRep{Err: err.Error()})
			return
		}
		t.attach(c, r, true)
	case "attach":
		h.mu.Lock()
		t := h.terms[req.ID]
		h.mu.Unlock()
		if t == nil {
			_ = writeLine(c, hostRep{Err: "no such terminal"})
			return
		}
		t.attach(c, r, false)
	default:
		_ = writeLine(c, hostRep{Err: "unknown request"})
	}
}

func (h *host) create(req hostReq) (*hosted, error) {
	h.mu.Lock()
	_, taken := h.terms[req.ID]
	h.mu.Unlock()
	if taken || req.ID == "" {
		return nil, errors.New("the terminal's id is taken")
	}
	p, err := startPTY(req.Argv, req.Dir, req.Env, req.Cols, req.Rows, h.dataDir, h.log)
	if err != nil {
		return nil, err
	}
	t := &hosted{h: h, p: p, prev: req.Prev, screen: newMirror(req.Cols, req.Rows),
		view: hostView{ID: req.ID, PID: p.PID(), Cols: req.Cols, Rows: req.Rows, Meta: req.Meta}}
	h.mu.Lock()
	h.terms[req.ID] = t
	h.mu.Unlock()
	return t, nil
}

func (t *hosted) start() {
	go func() {
		buf := make([]byte, 32<<10)
		for {
			n, err := t.p.Read(buf)
			if n > 0 {
				t.output(append([]byte(nil), buf[:n]...))
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		<-t.p.Exited()
		time.Sleep(50 * time.Millisecond) // its last words first
		t.outMu.Lock()
		defer t.outMu.Unlock()
		t.mu.Lock()
		t.view.Exited, t.view.Code = true, t.p.ExitCode()
		t.mu.Unlock()
		t.send(frameExit, []byte(fmt.Sprint(t.view.Code)))
	}()
}

// send writes a frame to the Mark attached, if any; one that takes nothing in
// for a while is let go, so the program does not wait for ever. Callers hold
// t.outMu.
func (t *hosted) send(typ byte, data []byte) {
	t.mu.Lock()
	c := t.conn
	t.mu.Unlock()
	if c == nil {
		return
	}
	_ = c.SetWriteDeadline(time.Now().Add(15 * time.Second))
	if writeFrame(c, typ, data) != nil {
		t.detach(c)
	}
}

func (t *hosted) output(data []byte) {
	t.outMu.Lock()
	defer t.outMu.Unlock()
	t.mu.Lock()
	// The console's questions: who it talks to, as it starts, and where the
	// cursor is. Mark answers the second; with no Mark, the host does.
	if !t.greeted && len(t.backlog) < 4096 {
		if i := bytes.Index(data, []byte(askWho)); i >= 0 {
			t.greeted = true
			data = append(append([]byte(nil), data[:i]...), data[i+len(askWho):]...)
			go func() { _, _ = t.p.Write([]byte(replyWho)) }()
		}
	}
	mine := false
	if bytes.Contains(data, []byte(askCursor)) {
		if mine = t.conn == nil; mine {
			data = bytes.ReplaceAll(data, []byte(askCursor), nil)
		} else {
			t.asked = true
		}
	}
	t.screen.feed(data)
	t.backlog = append(t.backlog, data...)
	if len(t.backlog) > backlogSize {
		cut := cutAt(t.backlog)
		t.modes.feed(t.backlog[:cut])
		t.backlog = append([]byte(nil), t.backlog[cut:]...)
	}
	if mine {
		t.answer()
	}
	t.mu.Unlock()
	if len(data) > 0 {
		t.send(frameOutput, data)
	}
}

// answer tells the console where its cursor is. Callers hold t.mu.
func (t *hosted) answer() {
	t.asked = false
	row, col := t.screen.cursor()
	go func() { _, _ = t.p.Write([]byte(fmt.Sprintf("\x1b[%d;%dR", row, col))) }()
}

// attach makes c this terminal's Mark, in place of any other, and serves it.
func (t *hosted) attach(c net.Conn, r *bufio.Reader, fresh bool) {
	t.outMu.Lock()
	t.mu.Lock()
	old := t.conn
	t.conn = c
	rep := hostRep{Terms: []hostView{t.view}}
	if !fresh {
		rep.Prev, rep.Backlog = t.prev, append(t.modes.sequence(), t.backlog...)
	}
	t.mu.Unlock()
	if old != nil {
		old.Close()
	}
	err := writeLine(c, rep)
	t.outMu.Unlock()
	if fresh {
		t.start()
	}
	defer t.detach(c)
	if err != nil {
		return
	}
	for {
		typ, data, err := readFrame(r)
		if err != nil {
			return
		}
		switch typ {
		case frameInput:
			_, _ = t.p.Write(data)
			if cursorReply.Match(data) {
				t.mu.Lock()
				t.asked = false
				t.mu.Unlock()
			}
		case frameResize:
			var s struct{ Cols, Rows int }
			if json.Unmarshal(data, &s) == nil && s.Cols > 1 && s.Rows > 0 {
				t.mu.Lock()
				t.view.Cols, t.view.Rows = s.Cols, s.Rows
				t.screen.resize(s.Cols, s.Rows)
				t.mu.Unlock()
				_ = t.p.Resize(s.Cols, s.Rows)
			}
		case frameMeta:
			t.mu.Lock()
			t.view.Meta = data
			t.mu.Unlock()
		case frameKill:
			t.h.mu.Lock()
			delete(t.h.terms, t.view.ID)
			t.h.mu.Unlock()
			_ = t.p.Close()
			return
		}
	}
}

// detach forgets a Mark that left. A question it took with it gets its answer.
func (t *hosted) detach(c net.Conn) {
	c.Close()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.conn != c {
		return
	}
	t.conn = nil
	if t.asked {
		t.answer()
	}
}

func readLine(r *bufio.Reader) ([]byte, error) {
	var out []byte
	for {
		part, err := r.ReadSlice('\n')
		out = append(out, part...)
		if err == nil {
			return out, nil
		}
		if !errors.Is(err, bufio.ErrBufferFull) || len(out) > maxFrame {
			return nil, err
		}
	}
}

func writeLine(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}

func writeFrame(w io.Writer, typ byte, data []byte) error {
	b := make([]byte, 5, 5+len(data))
	b[0] = typ
	binary.BigEndian.PutUint32(b[1:], uint32(len(data)))
	_, err := w.Write(append(b, data...))
	return err
}

func readFrame(r io.Reader) (byte, []byte, error) {
	var head [5]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(head[1:])
	if n > maxFrame {
		return 0, nil, errors.New("frame too big")
	}
	data := make([]byte, n)
	_, err := io.ReadFull(r, data)
	return head[0], data, err
}
