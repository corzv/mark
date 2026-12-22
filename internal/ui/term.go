package ui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"

	"mark/internal/term"
)

// The window's terminals and files: the terminal view draws each terminal over a
// websocket and opens files from it in its editor.

func (s *Server) routeTerms(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/term", s.termList)
	mux.HandleFunc("POST /api/term", s.termCreate)
	mux.HandleFunc("DELETE /api/term/{id}", s.termClose)
	mux.HandleFunc("POST /api/term/{id}/title", s.termTitle)
	mux.HandleFunc("POST /api/term/{id}/input", s.termInput)
	mux.HandleFunc("GET /api/term/{id}/ws", s.termWS)
	mux.HandleFunc("POST /api/term/{id}/follow", s.termFollow)
	mux.HandleFunc("GET /api/term/{id}/session", s.termSession)
	mux.HandleFunc("POST /api/term/{id}/shown", s.termShown)
	mux.HandleFunc("POST /api/term/{id}/look", s.termLook)
	mux.HandleFunc("POST /api/term/order", s.termOrder)
	mux.HandleFunc("POST /api/hook/terminal", s.termHook)
	mux.HandleFunc("POST /api/hook/status", s.termStatus)
	mux.HandleFunc("GET /api/fs/list", s.fsList)
	mux.HandleFunc("GET /api/fs/read", s.fsRead)
	mux.HandleFunc("POST /api/fs/write", s.fsWrite)
	mux.HandleFunc("GET /api/fs/resolve", s.fsResolve)
	mux.HandleFunc("GET /api/fs/stat", s.fsStat)
	mux.HandleFunc("GET /api/fs/find", s.fsFind)
	mux.HandleFunc("GET /api/fs/git", s.fsGit)
	mux.HandleFunc("GET /api/term/known", s.termKnown)
	mux.HandleFunc("GET /api/term/history", s.termHistory)
	mux.HandleFunc("GET /api/term/dirs", s.termDirs)
	mux.HandleFunc("POST /api/term/restore", s.termRestore)
	mux.HandleFunc("POST /api/fs/create", s.fsCreate)
	mux.HandleFunc("POST /api/fs/delete", s.fsDelete)
	mux.HandleFunc("POST /api/fs/rename", s.fsRename)
	mux.HandleFunc("POST /api/fs/reveal", s.fsReveal)
	mux.HandleFunc("POST /api/open", s.open)
	mux.HandleFunc("GET /api/apps", s.apps)
	mux.HandleFunc("GET /api/prefs", s.prefs)
	mux.HandleFunc("POST /api/prefs", s.savePrefs)
	mux.HandleFunc("GET /api/fs/raw", s.fsRaw)
	mux.HandleFunc("GET /api/fs/grep", s.fsGrep)
	mux.HandleFunc("POST /api/fs/drop", s.fsDrop)
}

func (s *Server) terms(w http.ResponseWriter) *term.Manager {
	if s.Terms == nil {
		http.Error(w, "terminals are off", http.StatusServiceUnavailable)
	}
	return s.Terms
}

func (s *Server) termList(w http.ResponseWriter, _ *http.Request) {
	m := s.terms(w)
	if m == nil {
		return
	}
	home, _ := os.UserHomeDir()
	writeJSON(w, map[string]any{"terms": m.List(), "shells": term.Shells(), "home": home,
		"saved": len(m.Saved()), "dirs": m.Dirs(8)}, nil)
}

// termDirs are the folders you work in most (frecency), for the explorer and
// for jumping.
func (s *Server) termDirs(w http.ResponseWriter, r *http.Request) {
	m := s.terms(w)
	if m == nil {
		return
	}
	n, _ := strconv.Atoi(r.URL.Query().Get("n"))
	if n <= 0 || n > 200 {
		n = 30
	}
	writeJSON(w, m.Dirs(n), nil)
}

// termRestore opens again the tabs that were open when Mark last ran: shells
// in their folders with their earlier output above, Claude Code resuming its
// session. Only when no terminal is open.
func (s *Server) termRestore(w http.ResponseWriter, r *http.Request) {
	m := s.terms(w)
	if m == nil {
		return
	}
	var in struct{ Cols, Rows int }
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in)
	if len(m.List()) > 0 {
		writeJSON(w, []term.Info{}, nil)
		return
	}
	saved := m.Saved()
	m.BeginRestore()
	out := []term.Info{}
	for _, t := range saved {
		spec := m.RestoreSpec(t, in.Cols, in.Rows)
		var (
			sess *term.Session
			err  error
		)
		if t.Kind == "claude" {
			if s.Claude == nil {
				continue
			}
			sess, err = s.Claude(spec)
		} else {
			sess, err = m.Create(spec)
		}
		if err != nil {
			s.Log.Warn("terminal not restored", "cwd", t.Cwd, "err", err)
			continue
		}
		out = append(out, sess.Info())
	}
	m.FinishRestore(saved)
	writeJSON(w, out, nil)
}

func (s *Server) termCreate(w http.ResponseWriter, r *http.Request) {
	m := s.terms(w)
	if m == nil {
		return
	}
	var in struct {
		Cwd     string `json:"cwd"`
		Shell   string `json:"shell"`
		Kind    string `json:"kind"`
		Cols    int    `json:"cols"`
		Rows    int    `json:"rows"`
		Resume  string `json:"resume"`  // claude: a session id to resume
		Account string `json:"account"` // claude: an account name
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var (
		sess *term.Session
		err  error
	)
	if in.Kind == "claude" {
		if s.Claude == nil {
			http.Error(w, "claude terminals are off", http.StatusServiceUnavailable)
			return
		}
		sess, err = s.Claude(term.Spec{Cwd: in.Cwd, Cols: in.Cols, Rows: in.Rows, Claude: in.Resume, Account: in.Account})
	} else {
		sess, err = m.Create(term.Spec{Cwd: in.Cwd, Shell: in.Shell, Cols: in.Cols, Rows: in.Rows})
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, sess.Info(), nil)
}

func (s *Server) termClose(w http.ResponseWriter, r *http.Request) {
	m := s.terms(w)
	if m == nil {
		return
	}
	writeJSON(w, map[string]bool{"ok": m.Close(r.PathValue("id"))}, nil)
}

func (s *Server) termTitle(w http.ResponseWriter, r *http.Request) {
	m := s.terms(w)
	if m == nil {
		return
	}
	sess := m.Get(r.PathValue("id"))
	text, err := readText(r)
	if sess == nil || err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	sess.SetTitle(truncate(text, 60))
	writeJSON(w, map[string]bool{"ok": true}, nil)
}

// termInput types text into a terminal: the composer under it sends here, as one
// paste followed by Enter when submit is set.
func (s *Server) termInput(w http.ResponseWriter, r *http.Request) {
	m := s.terms(w)
	if m == nil {
		return
	}
	sess := m.Get(r.PathValue("id"))
	if sess == nil {
		http.NotFound(w, r)
		return
	}
	var in struct {
		Text   string `json:"text"`
		Submit bool   `json:"submit"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var err error
	if in.Submit {
		err = sess.Submit(in.Text)
	} else {
		err = sess.Paste(in.Text)
	}
	writeJSON(w, map[string]bool{"ok": err == nil}, err)
}

// termLook sets a tab's color or pin.
func (s *Server) termLook(w http.ResponseWriter, r *http.Request) {
	m := s.terms(w)
	if m == nil {
		return
	}
	sess := m.Get(r.PathValue("id"))
	var in struct {
		Color  *string `json:"color"`
		Pinned *bool   `json:"pinned"`
	}
	if sess == nil || json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in) != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if in.Color != nil && len(*in.Color) > 16 {
		http.Error(w, "bad color", http.StatusBadRequest)
		return
	}
	sess.SetLook(in.Color, in.Pinned)
	writeJSON(w, sess.Info(), nil)
}

// termOrder keeps the order the tabs were arranged in.
func (s *Server) termOrder(w http.ResponseWriter, r *http.Request) {
	m := s.terms(w)
	if m == nil {
		return
	}
	var in struct {
		IDs []string `json:"ids"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in) != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	m.Reorder(in.IDs)
	w.WriteHeader(http.StatusNoContent)
}

// termShown keeps what the window draws for a terminal, to open it again after
// Mark restarts.
func (s *Server) termShown(w http.ResponseWriter, r *http.Request) {
	m := s.terms(w)
	if m == nil {
		return
	}
	sess := m.Get(r.PathValue("id"))
	if sess == nil {
		http.NotFound(w, r)
		return
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<20))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	sess.SetShown(b)
	w.WriteHeader(http.StatusNoContent)
}

// termFollow is the window's "follow on WhatsApp" switch for a terminal.
// termStatus keeps what Claude Code's status line says in a terminal (its
// `mark hook status`): the session's model, context, cost and the account's use.
func (s *Server) termStatus(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil || !json.Valid(body) {
		http.Error(w, "bad status", http.StatusBadRequest)
		return
	}
	id := r.URL.Query().Get("id")
	s.statusMu.Lock()
	if s.status == nil {
		s.status = map[string]json.RawMessage{}
	}
	s.status[id] = body
	s.statusMu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

// termSession is the Claude Code session in a terminal, for the status bar:
// what its transcript says (model, effort, context, MCP) and its status line
// (the account's use, cost…). {"ok":false} when no session runs there.
func (s *Server) termSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	out := map[string]any{"ok": false}
	if t := s.Terms; t != nil && t.Get(id) != nil {
		t := t.Get(id)
		in := t.Info()
		if in.Kind != "claude" && (in.State != "running" || in.Claude == "") {
			writeJSON(w, out, nil) // no Claude running there now
			return
		}
	}
	if s.Session != nil {
		if info, ok := s.Session(id); ok {
			out["ok"], out["session"] = true, info
		}
	}
	s.statusMu.Lock()
	st := s.status[id]
	s.statusMu.Unlock()
	if st != nil {
		out["ok"], out["status"] = true, st
	}
	writeJSON(w, out, nil)
}

func (s *Server) termFollow(w http.ResponseWriter, r *http.Request) {
	var in struct {
		On bool `json:"on"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in); err != nil || s.Follow == nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	id := r.PathValue("id")
	go s.Follow(id, in.On) // it messages WhatsApp
	writeJSON(w, map[string]bool{"ok": true}, nil)
}

// termHook answers a Claude Code hook sent by `mark hook terminal` from inside a
// terminal; the body is the hook's input and the answer is its output. It can
// wait for the owner (a permission asked on WhatsApp).
func (s *Server) termHook(w http.ResponseWriter, r *http.Request) {
	if s.Hook == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<20))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	out, err := s.Hook(r.Context(), r.URL.Query().Get("id"), body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if len(out) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(out)
}

// termWS streams a terminal: binary frames carry output (to the page) and
// keystrokes (from it); text frames carry JSON: events to the page, resizes from it.
func (s *Server) termWS(w http.ResponseWriter, r *http.Request) {
	m := s.terms(w)
	if m == nil {
		return
	}
	sess := m.Get(r.PathValue("id"))
	if sess == nil {
		http.NotFound(w, r)
		return
	}
	c, err := websocket.Accept(w, r, nil) // same origin only
	if err != nil {
		return
	}
	c.SetReadLimit(1 << 20)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer c.CloseNow()

	backlog, ch, unsub := sess.Subscribe()
	defer unsub()
	hello, _ := json.Marshal(struct {
		term.Event
		Again bool `json:"again"` // drawn before: the questions in the output have their answers
	}{term.Event{Type: "hello", Info: sess.Info()}, sess.View()})
	if err := c.Write(ctx, websocket.MessageText, hello); err != nil {
		return
	}
	// A restored tab's earlier output goes first, apart: the page pushes it into
	// the scrollback, by its own height, before the new console clears the screen.
	if prev := sess.Prev(); len(prev) > 0 {
		if c.Write(ctx, websocket.MessageText, []byte(`{"type":"prev"}`)) != nil || c.Write(ctx, websocket.MessageBinary, prev) != nil {
			return
		}
	}
	if len(backlog) > 0 {
		if err := c.Write(ctx, websocket.MessageBinary, backlog); err != nil {
			return
		}
	}
	// What comes from here on is happening now.
	if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"live"}`)); err != nil {
		return
	}
	go func() {
		defer cancel()
		for {
			typ, data, err := c.Read(ctx)
			if err != nil {
				return
			}
			if typ == websocket.MessageBinary {
				_, _ = sess.Write(data)
				continue
			}
			var ctl struct {
				Type       string `json:"type"`
				Cols, Rows int
			}
			if json.Unmarshal(data, &ctl) == nil && ctl.Type == "resize" {
				_ = sess.Resize(ctl.Cols, ctl.Rows)
			}
		}
	}()
	var held *term.Msg // a message read while joining output, sent next
	for {
		var msg term.Msg
		ok := true
		if held != nil {
			msg, held = *held, nil
			ok = msg.Event == nil || msg.Event.Type != "eof"
		} else {
			select {
			case <-ctx.Done():
				return
			case msg, ok = <-ch:
			}
		}
		if !ok {
			select {
			case <-sess.Done():
				c.Close(websocket.StatusNormalClosure, "closed")
			default:
				c.Close(websocket.StatusTryAgainLater, "behind") // the page reconnects
			}
			return
		}
		wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
		if msg.Event != nil {
			b, _ := json.Marshal(msg.Event)
			err = c.Write(wctx, websocket.MessageText, b)
		} else {
			var data []byte
			data, held = coalesce(msg.Data, ch)
			err = c.Write(wctx, websocket.MessageBinary, data)
		}
		wcancel()
		if err != nil {
			return
		}
	}
}

// coalesce joins output already waiting in ch into one frame, so a burst (a
// build log, a big diff) goes out in few writes. A message it reads that is not
// output (an event, or the channel closing) comes back to be sent next.
func coalesce(first []byte, ch <-chan term.Msg) ([]byte, *term.Msg) {
	out := first
	for len(out) < 256<<10 {
		select {
		case msg, ok := <-ch:
			if !ok {
				return out, &term.Msg{Event: &term.Event{Type: "eof"}}
			}
			if msg.Event != nil {
				return out, &msg
			}
			out = append(out, msg.Data...)
		default:
			return out, nil
		}
	}
	return out, nil
}

// ---------- files ----------

type fsEntry struct {
	Name  string    `json:"name"`
	Dir   bool      `json:"dir"`
	Size  int64     `json:"size"`
	MTime time.Time `json:"mtime"`
	Link  bool      `json:"link,omitempty"`
}

func cleanPath(p string) (string, error) {
	if p == "" {
		return "", errors.New("no path")
	}
	if strings.HasPrefix(p, "~") {
		home, _ := os.UserHomeDir()
		p = filepath.Join(home, p[1:])
	}
	if !filepath.IsAbs(p) {
		return "", errors.New("path must be absolute")
	}
	return filepath.Clean(p), nil
}

func (s *Server) fsList(w http.ResponseWriter, r *http.Request) {
	dir, err := cleanPath(r.URL.Query().Get("path"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	des, err := os.ReadDir(dir)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	out := make([]fsEntry, 0, len(des))
	for _, d := range des {
		e := fsEntry{Name: d.Name(), Dir: d.IsDir(), Link: d.Type()&os.ModeSymlink != 0}
		if info, err := d.Info(); err == nil {
			e.Size, e.MTime = info.Size(), info.ModTime()
		}
		if e.Link { // a junction or link to a folder lists as a folder
			if st, err := os.Stat(filepath.Join(dir, d.Name())); err == nil {
				e.Dir = st.IsDir()
			}
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	writeJSON(w, map[string]any{"path": dir, "parent": parentOf(dir), "entries": out}, nil)
}

func parentOf(dir string) string {
	p := filepath.Dir(dir)
	if p == dir {
		return ""
	}
	return p
}

const maxEdit = 8 << 20 // the editor opens text files up to this size

func (s *Server) fsRead(w http.ResponseWriter, r *http.Request) {
	p, err := cleanPath(r.URL.Query().Get("path"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	st, err := os.Stat(p)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if st.IsDir() {
		http.Error(w, "is a folder", http.StatusBadRequest)
		return
	}
	if st.Size() > maxEdit {
		http.Error(w, "too big to edit here ("+strconv.FormatInt(st.Size()>>20, 10)+" MB)", http.StatusRequestEntityTooLarge)
		return
	}
	b, err := os.ReadFile(p)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if !utf8.Valid(b) || strings.ContainsRune(string(b[:min(len(b), 8000)]), 0) {
		http.Error(w, "binary file", http.StatusUnsupportedMediaType)
		return
	}
	writeJSON(w, map[string]any{"path": p, "content": string(b), "mtime": stamp(st), "size": st.Size()}, nil)
}

// stamp is when a file changed, as text: a number in JavaScript cannot hold the
// nanoseconds, and the rounding read as someone else having changed the file.
func stamp(st os.FileInfo) string { return strconv.FormatInt(st.ModTime().UnixNano(), 10) }

func (s *Server) fsWrite(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path    string `json:"path"`
		Content string `json:"content"`
		MTime   string `json:"mtime"` // what the editor loaded; "" = new file
		Force   bool   `json:"force"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxEdit+64<<10)).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	p, err := cleanPath(in.Path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	mode := os.FileMode(0o644)
	if st, err := os.Stat(p); err == nil {
		if st.IsDir() {
			http.Error(w, "is a folder", http.StatusBadRequest)
			return
		}
		// Someone else (Claude, a formatter, git) changed it since it was opened.
		if !in.Force && in.MTime != "" && stamp(st) != in.MTime {
			http.Error(w, "changed on disk", http.StatusConflict)
			return
		}
		mode = st.Mode().Perm()
	}
	if err := os.WriteFile(p, []byte(in.Content), mode); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	st, _ := os.Stat(p)
	var mt string
	if st != nil {
		mt = stamp(st)
	}
	writeJSON(w, map[string]any{"ok": true, "mtime": mt}, nil)
}

// fsResolve turns a path printed in a terminal into a file the editor can open.
func (s *Server) fsResolve(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	p, line, col, ok := resolvePrinted(q.Get("path"), q.Get("cwd"))
	if !ok {
		http.Error(w, "relative path without a folder", http.StatusBadRequest)
		return
	}
	st, err := os.Stat(p)
	if err != nil {
		writeJSON(w, map[string]any{"exists": false}, nil)
		return
	}
	writeJSON(w, map[string]any{"exists": true, "path": p, "dir": st.IsDir(), "line": line, "col": col}, nil)
}

// resolvePrinted reads a path as tools print it (relative to cwd, in quotes,
// with :line:col or (line,col) after it) into an absolute path and a position.
func resolvePrinted(raw, cwd string) (path string, line, col int, ok bool) {
	raw = strings.Trim(strings.TrimSpace(raw), `"'[]<>,;`)
	if i := strings.LastIndex(raw, "("); i > 0 && strings.HasSuffix(raw, ")") && strings.Trim(raw[i+1:len(raw)-1], "0123456789,") == "" { // file.go(12,5)
		nums := strings.Split(raw[i+1:len(raw)-1], ",")
		line, _ = strconv.Atoi(nums[0])
		if len(nums) > 1 {
			col, _ = strconv.Atoi(nums[1])
		}
		raw = raw[:i]
	}
	raw = strings.Trim(raw, "()")
	for k := 0; k < 2; k++ { // file.go:12:5, file.go:12
		i := strings.LastIndex(raw, ":")
		if i <= 1 { // a drive letter's colon
			break
		}
		n, err := strconv.Atoi(raw[i+1:])
		if err != nil {
			break
		}
		col, line = line, n
		raw = raw[:i]
	}
	p := filepath.FromSlash(raw)
	if strings.HasPrefix(p, "~") {
		home, _ := os.UserHomeDir()
		p = filepath.Join(home, p[1:])
	}
	if !filepath.IsAbs(p) {
		if cwd == "" {
			return "", 0, 0, false
		}
		p = filepath.Join(cwd, p)
	}
	return filepath.Clean(p), line, col, true
}

// skipDirs are folders quick open never walks into.
var skipDirs = map[string]bool{"node_modules": true, ".git": true, ".hg": true, ".svn": true, "target": true, "dist": true,
	"build": true, ".next": true, ".nuxt": true, ".venv": true, "venv": true, "__pycache__": true, ".cache": true, ".turbo": true, "vendor": true}

// fsFind is quick open (Ctrl+P): files under root whose path contains the
// letters of q in order, best matches first.
func (s *Server) fsFind(w http.ResponseWriter, r *http.Request) {
	root, err := cleanPath(r.URL.Query().Get("root"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	q := strings.ToLower(strings.ReplaceAll(r.URL.Query().Get("q"), " ", ""))
	type hit struct {
		Path  string `json:"path"`
		Rel   string `json:"rel"`
		score int
	}
	var hits []hit
	seen := 0
	deadline := time.Now().Add(1500 * time.Millisecond)
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != root && (skipDirs[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if seen++; seen > 60000 || time.Now().After(deadline) {
			return filepath.SkipAll
		}
		rel, _ := filepath.Rel(root, p)
		if sc, ok := fuzzy(strings.ToLower(filepath.ToSlash(rel)), q); ok {
			hits = append(hits, hit{Path: p, Rel: filepath.ToSlash(rel), score: sc})
		}
		return nil
	})
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		return len(hits[i].Rel) < len(hits[j].Rel)
	})
	if len(hits) > 60 {
		hits = hits[:60]
	}
	writeJSON(w, map[string]any{"root": root, "hits": hits, "truncated": seen > 60000}, nil)
}

// fuzzy matches q's letters in order in the path s. A match in the file name
// alone beats one spread over the folders; consecutive letters and starts of
// words score more.
func fuzzy(s, q string) (int, bool) {
	if q == "" {
		return 0, true
	}
	name := strings.LastIndexByte(s, '/') + 1
	if sc, ok := subseq(s[name:], q, 0); ok {
		return 100 + sc - len(s[name:])/4, true
	}
	return subseq(s, q, name)
}

func subseq(s, q string, name int) (int, bool) {
	score, qi, prev := 0, 0, -2
	for i := 0; i < len(s) && qi < len(q); i++ {
		if s[i] != q[qi] {
			continue
		}
		score++
		if i == prev+1 {
			score += 3
		}
		if i == 0 || strings.IndexByte("/_-. ", s[i-1]) >= 0 {
			score += 2
		}
		if i >= name {
			score += 2
		}
		prev = i
		qi++
	}
	if qi < len(q) {
		return 0, false
	}
	if strings.Contains(s[name:], q) {
		score += 10
	}
	return score, true
}

// fsGit is the git status the explorer colors files with: for the repository
// that holds path, each changed file (absolute) with its state (M, A, D, U, R).
func (s *Server) fsGit(w http.ResponseWriter, r *http.Request) {
	dir, err := cleanPath(r.URL.Query().Get("path"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	top, err := gitOut(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		writeJSON(w, map[string]any{"repo": "", "files": map[string]string{}}, nil)
		return
	}
	root := filepath.Clean(strings.TrimSpace(top))
	out, err := gitOut(ctx, root, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	files := map[string]string{}
	if err == nil {
		recs := strings.Split(out, "\x00")
		for i := 0; i < len(recs); i++ {
			rec := recs[i]
			if len(rec) < 4 {
				continue
			}
			x, y, p := rec[0], rec[1], rec[3:]
			st := "M"
			switch {
			case x == '?':
				st = "U"
			case x == 'A':
				st = "A"
			case x == 'D' || y == 'D':
				st = "D"
			case x == 'R':
				st = "R"
				i++ // the old name follows
			}
			files[filepath.Join(root, filepath.FromSlash(p))] = st
		}
	}
	writeJSON(w, map[string]any{"repo": root, "files": files}, nil)
}

func gitOut(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	hideWindow(cmd)
	b, err := cmd.Output()
	return string(b), err
}

// shellWords are commands a shell knows without a program on the PATH: its
// builtins and the usual PowerShell aliases.
var shellWords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`cd ls dir cls clear echo cat type copy cp move mv del rm erase rd rmdir md mkdir pwd pushd popd
		set exit start where which history kill ps sleep sort select tee foreach % ? gci gc sc ii iwr irm sls measure fl ft
		write cd.. if for while do function return break continue param try catch throw source export alias unalias
		ren rename gl sl gi ni ri mi cpi clc cli gal gcm gps spps man help sudo code explorer`) {
		shellWords[w] = true
	}
}

// termHistory is PowerShell's own history (PSReadLine's file), oldest first,
// each command once, for the input's suggestions as you type. Mark's own
// helper commands and multi-line ones are left out.
func (s *Server) termHistory(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{"lines": shellHistory(psReadLineHistory(), 3000)}, nil)
}

func psReadLineHistory() string {
	if d, err := os.UserConfigDir(); err == nil { // %APPDATA%
		return filepath.Join(d, "Microsoft", "Windows", "PowerShell", "PSReadLine", "ConsoleHost_history.txt")
	}
	return ""
}

func shellHistory(path string, n int) []string {
	out := []string{}
	if path == "" {
		return out
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	seen := map[string]bool{}
	ends := func(i int) bool { return i >= 0 && strings.HasSuffix(strings.TrimRight(lines[i], " \t"), "`") }
	// Newest first, so a command repeated keeps its latest place.
	for i := len(lines) - 1; i >= 0 && len(out) < n; i-- {
		if ends(i) || ends(i-1) { // a line of a multi-line command (PSReadLine ends them with `)
			continue
		}
		l := lines[i]
		t := strings.TrimSpace(l)
		if t == "" || len(t) > 400 || seen[t] || strings.HasPrefix(t, "__Mark") || strings.HasPrefix(t, "Use-ClaudeAccount ") {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// termKnown tells the input which command names exist, to color them as you
// type (green, or red when the shell would not find them).
func (s *Server) termKnown(w http.ResponseWriter, r *http.Request) {
	out := map[string]bool{}
	for _, name := range strings.Split(r.URL.Query().Get("names"), ",") {
		name = strings.TrimSpace(name)
		if name == "" || len(out) > 40 {
			continue
		}
		low := strings.ToLower(name)
		known := shellWords[low] || verbNoun(name)
		if !known && !strings.ContainsAny(name, `/\`) {
			_, err := exec.LookPath(name)
			known = err == nil
		}
		if !known && strings.ContainsAny(name, `/\`) { // a path to a script or program
			_, err := os.Stat(name)
			known = err == nil
		}
		out[name] = known
	}
	writeJSON(w, out, nil)
}

// verbNoun reports whether name looks like a PowerShell cmdlet (Get-ChildItem).
func verbNoun(name string) bool {
	v, n, ok := strings.Cut(name, "-")
	return ok && len(v) > 1 && len(n) > 1 && v[0] >= 'A' && v[0] <= 'Z' && !strings.ContainsAny(n, " -")
}

// fsCreate makes a new empty file or folder from the explorer.
func (s *Server) fsCreate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path string `json:"path"`
		Dir  bool   `json:"dir"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	p, err := cleanPath(in.Path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if _, err := os.Stat(p); err == nil {
		http.Error(w, "it already exists", http.StatusConflict)
		return
	}
	if in.Dir {
		err = os.MkdirAll(p, 0o755)
	} else {
		if err = os.MkdirAll(filepath.Dir(p), 0o755); err == nil {
			err = os.WriteFile(p, nil, 0o644)
		}
	}
	writeJSON(w, map[string]any{"ok": err == nil, "path": p}, err)
}

// protected are folders the explorer never deletes or renames: a drive's root,
// the home folder and the folders right above it.
func protected(p string) bool {
	if filepath.Dir(p) == p {
		return true
	}
	if home, err := os.UserHomeDir(); err == nil {
		h := filepath.Clean(home)
		for d := h; ; d = filepath.Dir(d) {
			if strings.EqualFold(p, d) {
				return true
			}
			if filepath.Dir(d) == d {
				break
			}
		}
	}
	return false
}

// fsDelete moves a file or folder from the explorer to the Recycle Bin, so a
// slip can be undone there.
func (s *Server) fsDelete(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	p, err := cleanPath(in.Path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if protected(p) {
		http.Error(w, "that folder can't be deleted from here", http.StatusForbidden)
		return
	}
	if _, err := os.Lstat(p); err != nil {
		http.Error(w, "it no longer exists", http.StatusNotFound)
		return
	}
	writeJSON(w, map[string]bool{"ok": true}, toTrash(p))
}

// fsRename gives a file or folder a new name in the same folder.
func (s *Server) fsRename(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path string `json:"path"`
		Name string `json:"name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	p, err := cleanPath(in.Path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `\/:*?"<>|`) {
		http.Error(w, "invalid name", http.StatusBadRequest)
		return
	}
	if protected(p) {
		http.Error(w, "that folder can't be renamed from here", http.StatusForbidden)
		return
	}
	to := filepath.Join(filepath.Dir(p), name)
	// A change of case only (readme.md → README.md) is the same file on Windows.
	if _, err := os.Lstat(to); err == nil && !strings.EqualFold(to, p) {
		http.Error(w, "it already exists", http.StatusConflict)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "path": to}, os.Rename(p, to))
}

// fsReveal shows a file or folder selected in the system's file manager. In
// Mark's window the window does it itself, so it comes up in front.
func (s *Server) fsReveal(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path  string `json:"path"`
		Check bool   `json:"check"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	p, err := RevealablePath(in.Path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if in.Check {
		writeJSON(w, map[string]any{"ok": true, "path": p}, nil)
		return
	}
	writeJSON(w, map[string]bool{"ok": true}, Reveal(p))
}

// RevealablePath checks that target exists and returns its clean path.
func RevealablePath(target string) (string, error) {
	p, err := cleanPath(target)
	if err != nil {
		return "", err
	}
	if _, err := os.Lstat(p); err != nil {
		return "", errors.New("no such file")
	}
	return p, nil
}

// Reveal shows path selected in the system's file manager.
func Reveal(path string) error { return reveal(path) }

// fsStat tells the editor whether an open file changed on disk.
func (s *Server) fsStat(w http.ResponseWriter, r *http.Request) {
	p, err := cleanPath(r.URL.Query().Get("path"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	st, err := os.Stat(p)
	if err != nil {
		writeJSON(w, map[string]any{"exists": false}, nil)
		return
	}
	writeJSON(w, map[string]any{"exists": true, "mtime": stamp(st), "size": st.Size(), "dir": st.IsDir()}, nil)
}

// runnable are extensions Windows would run rather than show: a click must not
// start a program or a script.
var runnable = map[string]bool{".exe": true, ".com": true, ".bat": true, ".cmd": true, ".ps1": true, ".psm1": true, ".vbs": true,
	".vbe": true, ".js": true, ".jse": true, ".wsf": true, ".wsh": true, ".msi": true, ".msp": true, ".scr": true, ".pif": true,
	".hta": true, ".cpl": true, ".jar": true, ".reg": true, ".lnk": true, ".url": true, ".appref-ms": true, ".application": true, ".sys": true, ".dll": true}

// OpenableFile checks that target is an existing file that opens in an app
// rather than running (not a program or a script), and returns its clean path.
func OpenableFile(target string) (string, error) {
	p, err := cleanPath(target)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return "", errors.New("no such file")
	}
	if runnable[strings.ToLower(filepath.Ext(p))] {
		return "", errors.New("it is a program or script: a click doesn't open it")
	}
	return p, nil
}

// open shows a web link in a browser, or a file (an image, a PDF, a video) in
// an app: the default one or the one asked for. The default app never gets a
// program or a script: it would run it.
func (s *Server) open(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Target
		Check bool `json:"check"` // only say whether it may be opened
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	argv, err := in.command(s.dataDir)
	if err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	if in.Check { // the window opens it itself, in front
		writeJSON(w, map[string]any{"ok": true, "path": in.Target.Target}, nil)
		return
	}
	switch {
	case argv != nil:
		run := startApp
		if s.OpenApp != nil {
			run = s.OpenApp
		}
		err = run(argv)
	case isWeb(in.Target.Target):
		if s.Open == nil {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		err = s.Open(in.Target.Target)
	case s.OpenLocal != nil:
		err = s.OpenLocal(in.Target.Target)
	default:
		err = openLocal(in.Target.Target)
	}
	writeJSON(w, map[string]bool{"ok": true}, err)
}

func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}
