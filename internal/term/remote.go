package term

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Host starts the process that keeps the consoles (see host.go): it must run
// Serve on dataDir and outlive this one. A Manager without one keeps the
// consoles itself, and they end with it.
type Host func(dataDir string) error

// dialHost connects to the host and sends req; its answer comes with the
// connection, which is then the terminal's stream (create, attach).
func (m *Manager) dialHost(req hostReq, start bool) (net.Conn, *bufio.Reader, hostRep, error) {
	var in hostInfo
	try := func() (net.Conn, error) {
		b, err := os.ReadFile(filepath.Join(m.DataDir, "run", hostFile))
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(b, &in); err != nil {
			return nil, err
		}
		if in.Proto != hostProto && req.Op != "quit" {
			return nil, fmt.Errorf("the terminal host speaks another version (%d)", in.Proto)
		}
		return net.DialTimeout("tcp", in.Addr, 2*time.Second)
	}
	c, err := try()
	if err != nil && start {
		if err := m.Host(m.DataDir); err != nil {
			return nil, nil, hostRep{}, fmt.Errorf("start the terminal host: %w", err)
		}
		for end := time.Now().Add(15 * time.Second); err != nil && time.Now().Before(end); {
			time.Sleep(40 * time.Millisecond)
			c, err = try()
		}
	}
	if err != nil {
		return nil, nil, hostRep{}, err
	}
	req.Token = in.Token
	_ = c.SetDeadline(time.Now().Add(20 * time.Second))
	r := bufio.NewReaderSize(c, 64<<10)
	var rep hostRep
	if err = writeLine(c, req); err == nil {
		var line []byte
		if line, err = readLine(r); err == nil {
			err = json.Unmarshal(line, &rep)
		}
	}
	if err == nil && rep.Err != "" {
		err = errors.New(rep.Err)
	}
	if err != nil {
		c.Close()
		return nil, nil, rep, err
	}
	_ = c.SetDeadline(time.Time{})
	if raw, err := json.Marshal(in); err == nil {
		m.mu.Lock()
		m.hostAt = raw
		m.mu.Unlock()
	}
	return c, r, rep, nil
}

// keepHost writes the host's address again if its file is gone while terminals
// run in it: without it the next Mark would not find them. The host does the
// same; one that an older Mark started does not.
func (m *Manager) keepHost() {
	path := filepath.Join(m.DataDir, "run", hostFile)
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		return
	}
	m.mu.Lock()
	raw, live := m.hostAt, false
	for _, s := range m.terms {
		if p, ok := s.p.(*remotePTY); ok {
			select {
			case <-p.exited:
			default:
				live = true
			}
		}
	}
	m.mu.Unlock()
	if !live || raw == nil {
		return
	}
	err := os.WriteFile(path, raw, 0o600)
	m.Log.Warn("the terminals' address was gone; written again", "err", err)
}

// StopHost ends the terminals of the Mark at dataDir, whoever started them.
func StopHost(dataDir string) {
	m := &Manager{DataDir: dataDir}
	if c, _, _, err := m.dialHost(hostReq{Op: "quit"}, false); err == nil {
		c.Close()
	}
}

// remotePTY is a console the host owns.
type remotePTY struct {
	c       net.Conn
	wmu     sync.Mutex
	out     chan []byte
	rest    []byte
	pid     int
	once    sync.Once
	exited  chan struct{}
	code    int
	leaving chan struct{} // closed when Mark goes and the console stays
	left    sync.Once
}

func newRemote(c net.Conn, r *bufio.Reader, v hostView) *remotePTY {
	p := &remotePTY{c: c, out: make(chan []byte, 8), pid: v.PID, exited: make(chan struct{}), leaving: make(chan struct{})}
	if v.Exited {
		p.end(v.Code)
	}
	go func() {
		defer close(p.out)
		for {
			typ, data, err := readFrame(r)
			if err != nil {
				select {
				case <-p.leaving:
				default:
					p.end(-1) // the host is gone, and the console with it
				}
				return
			}
			switch typ {
			case frameOutput:
				select {
				case p.out <- data:
				case <-p.leaving:
					return
				}
			case frameExit:
				code, _ := strconv.Atoi(string(data))
				p.end(code)
			}
		}
	}()
	return p
}

func (p *remotePTY) end(code int) { p.once.Do(func() { p.code = code; close(p.exited) }) }

func (p *remotePTY) Read(b []byte) (int, error) {
	if len(p.rest) == 0 {
		data, ok := <-p.out
		if !ok {
			return 0, io.EOF
		}
		p.rest = data
	}
	n := copy(b, p.rest)
	p.rest = p.rest[n:]
	return n, nil
}

func (p *remotePTY) frame(typ byte, data []byte) error {
	p.wmu.Lock()
	defer p.wmu.Unlock()
	_ = p.c.SetWriteDeadline(time.Now().Add(15 * time.Second))
	return writeFrame(p.c, typ, data)
}

func (p *remotePTY) Write(b []byte) (int, error) { return len(b), p.frame(frameInput, b) }
func (p *remotePTY) Resize(cols, rows int) error {
	b, _ := json.Marshal(map[string]int{"cols": cols, "rows": rows})
	return p.frame(frameResize, b)
}
func (p *remotePTY) PID() int                { return p.pid }
func (p *remotePTY) Exited() <-chan struct{} { return p.exited }
func (p *remotePTY) ExitCode() int           { <-p.exited; return p.code }

// Close ends the console.
func (p *remotePTY) Close() error {
	err := p.frame(frameKill, nil)
	p.leave()
	return err
}

// leave lets the console go on without this Mark.
func (p *remotePTY) leave() {
	p.left.Do(func() {
		close(p.leaving)
		p.c.Close()
	})
}

// kept is the note Mark keeps with a console: what it takes to be its terminal
// again after a restart.
type kept struct {
	Info Info   `json:"info"`
	Key  string `json:"key"`
}

// note sends the host the terminal's note, when a host keeps its console.
func (s *Session) note() {
	p, ok := s.p.(*remotePTY)
	if !ok {
		return
	}
	s.mu.Lock()
	b, _ := json.Marshal(kept{Info: s.in, Key: s.key})
	s.mu.Unlock()
	_ = p.frame(frameMeta, b)
}

// start opens a console, in the host when there is one.
func (m *Manager) start(id string, argv []string, cwd string, env []string, cols, rows int, prev []byte) (pty, error) {
	if m.Host != nil {
		c, r, rep, err := m.dialHost(hostReq{Op: "create", ID: id, Argv: argv, Dir: cwd, Env: env, Cols: cols, Rows: rows, Prev: prev}, true)
		if err == nil && len(rep.Terms) == 1 {
			return newRemote(c, r, rep.Terms[0]), nil
		}
		m.Log.Warn("the terminal host did not open it; this terminal ends with Mark", "err", err)
	}
	return startPTY(argv, cwd, env, cols, rows, m.DataDir, m.Log)
}

// Reattach takes up the terminals that went on while Mark was away, with what
// they printed meanwhile, and returns them. Call it once, before any other.
func (m *Manager) Reattach() []Info {
	if m.Host == nil {
		return nil
	}
	c, _, rep, err := m.dialHost(hostReq{Op: "list"}, false)
	if err != nil {
		StopHost(m.DataDir) // one this Mark can't talk to: its tabs open again as new
		return nil
	}
	c.Close()
	sort.Slice(rep.Terms, func(i, j int) bool { return idLess(rep.Terms[i].ID, rep.Terms[j].ID) })
	var out []Info
	for _, v := range rep.Terms {
		c, r, rep, err := m.dialHost(hostReq{Op: "attach", ID: v.ID}, false)
		if err != nil || len(rep.Terms) != 1 {
			m.Log.Warn("terminal not taken up again", "id", v.ID, "err", err)
			continue
		}
		v = rep.Terms[0]
		var k kept
		if json.Unmarshal(v.Meta, &k) != nil || k.Key == "" {
			k = kept{Info: Info{Title: "terminal", Kind: "shell", Started: time.Now()}, Key: newKey()}
		}
		in := k.Info
		in.ID, in.Cols, in.Rows = v.ID, v.Cols, v.Rows
		// Its window drew it before and answered its questions.
		s := &Session{m: m, p: newRemote(c, r, v), subs: map[chan Msg]struct{}{}, done: make(chan struct{}),
			screen: newMirror(v.Cols, v.Rows), key: k.Key, prev: rep.Prev, viewed: true, greeted: true, in: in}
		s.replay(rep.Backlog)
		// cmd marks its prompts, not the start of a command: one that still runs
		// leaves its last prompt as the last word.
		if in.Shell == "cmd" && in.State == StateRunning && !strings.HasSuffix(strings.TrimSpace(s.screen.line()), ">") {
			s.in.State = StateRunning
		}
		if v.Exited {
			s.in.State, s.in.ExitCode = StateExited, v.Code
		}
		m.mu.Lock()
		if n, _ := strconv.Atoi(v.ID); n > m.next {
			m.next = n
		}
		m.terms[v.ID] = s
		m.saveLater()
		m.mu.Unlock()
		was := s.in
		s.in.Remote = "" // whoever followed it does so again
		s.run()
		out = append(out, was)
		m.Log.Info("terminal taken up again", "id", v.ID, "kind", in.Kind, "cwd", s.in.Cwd)
	}
	return out
}

// replay takes in what a console printed before, without acting on it.
func (s *Session) replay(data []byte) {
	s.modes.feed(data)
	s.backlog = append(s.backlog, data...)
	s.screen.feed(data)
	s.replayed = true
	s.scanOSC(data)
	s.replayed = false
}

// Detach leaves the terminals running in their host: Mark is restarting. Those
// with no host end.
func (m *Manager) Detach() {
	m.keepHost()
	m.keepOutput()
	m.saveState()
	m.mu.Lock()
	if m.saveTimer != nil {
		m.saveTimer.Stop()
		m.saveTimer = nil
	}
	m.restoring = true
	all := m.terms
	m.terms = map[string]*Session{}
	m.mu.Unlock()
	for _, s := range all {
		if p, ok := s.p.(*remotePTY); ok {
			s.note()
			p.leave()
			continue
		}
		s.close()
	}
}
