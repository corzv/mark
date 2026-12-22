// Package ui serves Mark's window: one page and a small JSON API on 127.0.0.1.
// The window (mark console) finds the address and token in run/ui.json.
package ui

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"mark/internal/bridge"
	"mark/internal/store"
	"mark/internal/term"
)

//go:embed index.html
var indexHTML []byte

// fonts are the window's typefaces (SIL OFL, licenses next to them); the page's
// CSP allows no outside origin, so they are served from here.
//
//go:embed icon.png
var icon []byte

//go:embed fonts/*.woff2
var fonts embed.FS

// assets are the terminal view's scripts and styles (xterm.js, CodeMirror), built
// from web/ by web/build.mjs.
//
//go:embed assets
var assets embed.FS

// Bridge is what the window can ask of Mark.
type Bridge interface {
	Snapshot() bridge.Snapshot
	Resolve(text string) bool
	HandleBar(text string)
	StopTask() bool
	AddNote(raw string) (store.Note, error)
	Kill(reason string)
	Command(text string) []string
	Team() (bridge.TeamView, error)
	SavePerson(name, phone, code string) (store.Person, error)
	SetGrants(name string, grants []string, code string) error
	SetGitHub(name, login string) error
	SendOnboarding(name string, renew bool, code string) (string, error)
	Avatar(name string) (string, error)
}

// ConnIn is an MCP connection made in the window. The token goes to the
// encrypted vault, never to a file.
type ConnIn struct {
	Name    string `json:"name"`
	Type    string `json:"type"` // http | sse | stdio
	URL     string `json:"url"`
	Command string `json:"command"` // stdio: command and arguments
	Token   string `json:"token"`
	Header  string `json:"header"` // http: header for the token (Authorization: Bearer …)
	EnvVar  string `json:"envVar"` // stdio: variable for the token
	Code    string `json:"code"`
}

// TeamAdmin makes MCP connections from the window.
type TeamAdmin interface {
	SaveConnection(ConnIn) error
	DeleteConnection(name string) error
}

// Accounts manages the Claude accounts from the window.
type Accounts interface {
	List() any
	Add(name, dir string) error
	Remove(name string) error
	Login(name string) error
}

// Server is the window's backend.
type Server struct {
	Bridge  Bridge
	Store   *store.Store
	System  func() any              // services, connections, resources
	Actions map[string]func() error // fixes the window can trigger, by id
	Accts   Accounts
	Team    TeamAdmin
	// Shutdown stops Mark and everything it runs (the window closing, when Mark lives with it).
	Shutdown func()
	// Restart starts Mark again; Update builds and installs a new one first.
	Restart func(what string) error
	Update  func(ctx context.Context) error
	Build   string // names this build, so a page from another one reloads
	Log     *slog.Logger
	// Terms are the window's terminals; Claude opens one running Claude Code.
	Terms  *term.Manager
	Claude func(term.Spec) (*term.Session, error)
	// Open shows a web link in the default browser; OpenLocal opens a file in
	// its default app (nil: the system's, as Explorer does).
	Open      func(target string) error
	OpenLocal func(path string) error
	// OpenApp starts a program on something (nil: really).
	OpenApp func(argv []string) error
	// Hook answers a Claude Code hook from a terminal (`mark hook terminal`).
	Hook func(ctx context.Context, id string, body []byte) ([]byte, error)
	// Follow lets WhatsApp follow terminal id, or stops following when on is false.
	Follow func(id string, on bool)
	// Session describes the Claude Code session in terminal id (model, effort,
	// context, MCP servers), for the status bar.
	Session func(id string) (any, bool)

	statusMu sync.Mutex
	status   map[string]json.RawMessage // terminal id → Claude Code's last status line JSON

	dataDir string
	prefsMu sync.Mutex

	token string
	addr  string
	srv   *http.Server
}

// Info is what run/ui.json holds.
type Info struct {
	URL   string `json:"url"`
	Token string `json:"token"`
	PID   int    `json:"pid"`
}

// InfoPath is where the running Mark leaves its window address.
func InfoPath(dataDir string) string { return filepath.Join(dataDir, "run", "ui.json") }

// ReadInfo reads the window address of the running Mark.
func ReadInfo(dataDir string) (Info, error) {
	var in Info
	b, err := os.ReadFile(InfoPath(dataDir))
	if err != nil {
		return in, err
	}
	err = json.Unmarshal(b, &in)
	return in, err
}

// Start listens on a random local port and writes run/ui.json.
func (s *Server) Start(ctx context.Context, dataDir string) error {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return err
	}
	s.token, s.dataDir = hex.EncodeToString(buf), dataDir
	// Where the Mark before this one was, so that a restart does not reload the
	// page: its file is only there when that one did not close on purpose.
	var ln net.Listener
	err := errors.New("no Mark before")
	if was, werr := ReadInfo(dataDir); werr == nil && len(was.Token) == len(s.token) {
		if ln, err = net.Listen("tcp", strings.TrimPrefix(was.URL, "http://")); err == nil {
			s.token = was.Token
		}
	}
	if err != nil {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		return err
	}
	s.addr = ln.Addr().String()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.index)
	mux.HandleFunc("GET /api/state", s.state)
	mux.HandleFunc("GET /api/thread", s.thread)
	mux.HandleFunc("GET /api/messages", s.messages)
	mux.HandleFunc("GET /api/notes", s.notes)
	mux.HandleFunc("POST /api/notes", s.addNote)
	mux.HandleFunc("POST /api/notes/{id}", s.updateNote)
	mux.HandleFunc("DELETE /api/notes/{id}", s.deleteNote)
	mux.HandleFunc("POST /api/send", s.send)
	mux.HandleFunc("POST /api/reply", s.reply)
	mux.HandleFunc("POST /api/stop", s.stop)
	mux.HandleFunc("POST /api/action/{id}", s.action)
	mux.HandleFunc("POST /api/kill", s.kill)
	mux.HandleFunc("POST /api/command", s.command)
	mux.HandleFunc("GET /api/team", s.team)
	mux.HandleFunc("GET /api/accounts", s.accounts)
	mux.HandleFunc("POST /api/accounts", s.addAccount)
	mux.HandleFunc("DELETE /api/accounts/{name}", s.removeAccount)
	mux.HandleFunc("POST /api/accounts/{name}/login", s.loginAccount)
	mux.HandleFunc("POST /api/shutdown", s.shutdown)
	mux.HandleFunc("POST /api/restart", s.restart)
	mux.HandleFunc("POST /api/update", s.update)
	mux.HandleFunc("POST /api/people", s.savePerson)
	mux.HandleFunc("POST /api/people/{name}/grants", s.setGrants)
	mux.HandleFunc("POST /api/people/{name}/onboarding", s.onboarding)
	mux.HandleFunc("GET /api/people/{name}/avatar", s.avatar)
	mux.HandleFunc("POST /api/connections", s.saveConn)
	mux.HandleFunc("DELETE /api/connections/{name}", s.deleteConn)
	mux.HandleFunc("GET /fonts/{file}", s.font)
	mux.HandleFunc("GET /icon.png", s.icon)
	mux.HandleFunc("GET /assets/{file}", s.asset)
	s.routeTerms(mux)
	s.srv = &http.Server{Handler: s.guard(mux), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := s.srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.Log.Error("ui server", "err", err)
		}
	}()
	go func() { <-ctx.Done(); _ = s.srv.Close() }()

	info, _ := json.Marshal(Info{URL: "http://" + s.addr, Token: s.token, PID: os.Getpid()})
	path := InfoPath(dataDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(path, info, 0o600); err != nil {
		return err
	}
	s.Log.Info("window server listening", "addr", s.addr)
	return nil
}

const cookieName = "mark_ui"

// guard lets in only this host name and the owner's token: the token arrives once
// as ?t=… on the first load and is then kept in a same-site cookie.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != s.addr { // DNS rebinding
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		ok := false
		if t := r.URL.Query().Get("t"); t != "" && r.Method == http.MethodGet && r.URL.Path == "/" {
			if subtle.ConstantTimeCompare([]byte(t), []byte(s.token)) == 1 {
				http.SetCookie(w, &http.Cookie{Name: cookieName, Value: s.token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
				ok = true
			}
		}
		if c, err := r.Cookie(cookieName); err == nil && subtle.ConstantTimeCompare([]byte(c.Value), []byte(s.token)) == 1 {
			ok = true
		}
		// The window process (mark console) asks Mark to stop with the token from run/ui.json.
		if t, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); found && subtle.ConstantTimeCompare([]byte(t), []byte(s.token)) == 1 {
			ok = true
		}
		if !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodGet && r.Header.Get("X-Mark") != "1" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) index(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; media-src 'self'; frame-src 'self'; font-src 'self'; connect-src 'self' ws://"+s.addr)
	_, _ = w.Write(indexHTML)
}

func writeJSON(w http.ResponseWriter, v any, err error) {
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func startOfDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

// today is the day's activity for the window.
type today struct {
	store.DayStats
	Hours []int `json:"hours"` // runs started in each hour, 0..23
}

func (s *Server) state(w http.ResponseWriter, _ *http.Request) {
	day := startOfDay(time.Now())
	stats, err := s.Store.StatsSince(day)
	t := today{DayStats: stats}
	if err == nil {
		t.Hours, err = s.Store.TurnsPerHour(day)
	}
	var system any
	if s.System != nil {
		system = s.System()
	}
	writeJSON(w, map[string]any{"now": time.Now(), "bridge": snapshotEN(s.Bridge.Snapshot()), "system": system, "today": t, "build": s.Build}, err)
}

// icon is the app icon (brand/mark-icon.png), at the heart of the system view.
func (s *Server) icon(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	_, _ = w.Write(icon)
}

func (s *Server) asset(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	b, err := assets.ReadFile("assets/" + name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	switch {
	case strings.HasSuffix(name, ".js"):
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	case strings.HasSuffix(name, ".css"):
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	default:
		http.NotFound(w, r)
		return
	}
	_, _ = w.Write(b)
}

func (s *Server) font(w http.ResponseWriter, r *http.Request) {
	b, err := fonts.ReadFile("fonts/" + r.PathValue("file"))
	if err != nil || !strings.HasSuffix(r.PathValue("file"), ".woff2") {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "font/woff2")
	_, _ = w.Write(b)
}

// avatar serves someone's profile picture (WhatsApp's or GitHub's); 404 when
// there is none, and the window shows their initials.
func (s *Server) avatar(w http.ResponseWriter, r *http.Request) {
	path, err := s.Bridge.Avatar(r.PathValue("name"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	ct := http.DetectContentType(data)
	if !strings.HasPrefix(ct, "image/") {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "private, max-age=86400") // the page adds ?v= when it changes
	_, _ = w.Write(data)
}

// kill is the window's stop-everything switch; resuming needs /start from WhatsApp.
func (s *Server) kill(w http.ResponseWriter, _ *http.Request) {
	s.Bridge.Kill("botón de la ventana")
	writeJSON(w, map[string]bool{"ok": true}, nil)
}

func (s *Server) thread(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 30
	}
	runs, err := s.Store.RecentRuns(limit)
	writeJSON(w, runs, err)
}

// messages are the latest ones between Mark and other people, oldest first.
func (s *Server) messages(w http.ResponseWriter, _ *http.Request) {
	msgs, err := s.Store.RecentContactMessages("", 400)
	if msgs == nil {
		msgs = []store.ContactMessage{}
	}
	writeJSON(w, msgs, err)
}

func (s *Server) notes(w http.ResponseWriter, _ *http.Request) {
	notes, err := s.Store.Notes(true, 500)
	if notes == nil {
		notes = []store.Note{}
	}
	writeJSON(w, notes, err)
}

type textIn struct {
	Text string `json:"text"`
}

func readText(r *http.Request) (string, error) {
	var in textIn
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 64<<10)).Decode(&in); err != nil {
		return "", err
	}
	in.Text = strings.TrimSpace(in.Text)
	if in.Text == "" {
		return "", errors.New("empty text")
	}
	return in.Text, nil
}

func (s *Server) addNote(w http.ResponseWriter, r *http.Request) {
	text, err := readText(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	n, err := s.Bridge.AddNote(text)
	writeJSON(w, n, err)
}

func (s *Server) updateNote(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	var in struct {
		Done bool `json:"done"`
		// With an edit the note is rewritten instead.
		Edit *store.Note `json:"edit"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4<<10)).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if in.Edit != nil {
		if err := s.Store.EditNote(id, *in.Edit); err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, map[string]bool{"ok": true}, nil)
		return
	}
	writeJSON(w, map[string]bool{"ok": true}, s.Store.SetNoteDone(id, in.Done))
}

func (s *Server) deleteNote(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]bool{"ok": true}, s.Store.DeleteNote(id))
}

func (s *Server) send(w http.ResponseWriter, r *http.Request) {
	text, err := readText(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	go s.Bridge.HandleBar(text)
	writeJSON(w, map[string]bool{"ok": true}, nil)
}

func (s *Server) reply(w http.ResponseWriter, r *http.Request) {
	text, err := readText(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]bool{"ok": s.Bridge.Resolve(text)}, nil)
}

func (s *Server) stop(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]bool{"ok": s.Bridge.StopTask()}, nil)
}

func (s *Server) action(w http.ResponseWriter, r *http.Request) {
	f, ok := s.Actions[r.PathValue("id")]
	if !ok {
		http.Error(w, "unknown action", http.StatusNotFound)
		return
	}
	writeJSON(w, map[string]bool{"ok": true}, f())
}

// command runs an owner command (/clear, /agenda…) and returns its replies.
func (s *Server) command(w http.ResponseWriter, r *http.Request) {
	text, err := readText(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	out := []string{}
	for _, r := range s.Bridge.Command(text) {
		out = append(out, english(r))
	}
	if out == nil {
		out = []string{}
	}
	writeJSON(w, map[string]any{"replies": out}, nil)
}

func (s *Server) team(w http.ResponseWriter, _ *http.Request) {
	v, err := s.Bridge.Team()
	v = teamEN(v)
	writeJSON(w, v, err)
}

func (s *Server) accounts(w http.ResponseWriter, _ *http.Request) {
	if s.Accts == nil {
		writeJSON(w, map[string]any{}, nil)
		return
	}
	writeJSON(w, s.Accts.List(), nil)
}

// fail answers a user-facing error as JSON, so the window can show it.
func fail(w http.ResponseWriter, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnprocessableEntity)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": english(err.Error())})
}

func (s *Server) addAccount(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
		Dir  string `json:"dir"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4<<10)).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if s.Accts == nil {
		fail(w, errors.New("not available"))
		return
	}
	if err := s.Accts.Add(strings.TrimSpace(in.Name), strings.TrimSpace(in.Dir)); err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, map[string]bool{"ok": true}, nil)
}

func (s *Server) removeAccount(w http.ResponseWriter, r *http.Request) {
	if s.Accts == nil {
		fail(w, errors.New("not available"))
		return
	}
	if err := s.Accts.Remove(r.PathValue("name")); err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, map[string]bool{"ok": true}, nil)
}

func (s *Server) loginAccount(w http.ResponseWriter, r *http.Request) {
	if s.Accts == nil {
		fail(w, errors.New("not available"))
		return
	}
	if err := s.Accts.Login(r.PathValue("name")); err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, map[string]bool{"ok": true}, nil)
}

// shutdown stops Mark after answering.
func (s *Server) shutdown(w http.ResponseWriter, _ *http.Request) {
	if s.Shutdown == nil {
		http.Error(w, "not available", http.StatusNotImplemented)
		return
	}
	writeJSON(w, map[string]bool{"ok": true}, nil)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	s.Log.Info("shutdown requested by the window")
	_ = os.Remove(InfoPath(s.dataDir))
	go s.Shutdown()
}

// restart starts Mark again once it is idle; its terminals go on. After
// `mark update` put a new one in place, what is "update".
func (s *Server) restart(w http.ResponseWriter, r *http.Request) {
	var in struct {
		What string `json:"what"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in)
	if s.Restart == nil {
		http.Error(w, "not available", http.StatusNotImplemented)
		return
	}
	writeJSON(w, map[string]bool{"ok": true}, s.Restart(in.What))
}

// update builds Mark from its source, puts it in place and restarts. It answers
// once the build is in place, or with why it is not.
func (s *Server) update(w http.ResponseWriter, r *http.Request) {
	if s.Update == nil {
		http.Error(w, "not available", http.StatusNotImplemented)
		return
	}
	if err := s.Update(context.WithoutCancel(r.Context())); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]bool{"ok": true}, nil)
}

func (s *Server) saveConn(w http.ResponseWriter, r *http.Request) {
	var in ConnIn
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 16<<10)).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.teamDo(w, func() error { return s.Team.SaveConnection(in) })
}

func (s *Server) deleteConn(w http.ResponseWriter, r *http.Request) {
	s.teamDo(w, func() error { return s.Team.DeleteConnection(r.PathValue("name")) })
}

func (s *Server) teamDo(w http.ResponseWriter, f func() error) {
	if s.Team == nil {
		fail(w, errors.New("not available"))
		return
	}
	if err := f(); err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, map[string]bool{"ok": true}, nil)
}

// savePerson adds or updates someone in the agenda; it tells them nothing.
func (s *Server) savePerson(w http.ResponseWriter, r *http.Request) {
	var in struct{ Name, Phone, Code string }
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4<<10)).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	p, err := s.Bridge.SavePerson(in.Name, in.Phone, in.Code)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, map[string]string{"name": p.Name}, nil)
}

// setGrants replaces someone's permissions.
func (s *Server) setGrants(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Grants []string `json:"grants"`
		Code   string   `json:"code"`
		GitHub *string  `json:"github"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 16<<10)).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if in.GitHub != nil {
		if err := s.Bridge.SetGitHub(r.PathValue("name"), *in.GitHub); err != nil {
			fail(w, err)
			return
		}
	}
	if err := s.Bridge.SetGrants(r.PathValue("name"), in.Grants, in.Code); err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, map[string]bool{"ok": true}, nil)
}

// onboarding sends someone Mark's introduction, their permissions and (new or
// renewed) authenticator.
func (s *Server) onboarding(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Renew bool   `json:"renew"`
		Code  string `json:"code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4<<10)).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	msg, err := s.Bridge.SendOnboarding(r.PathValue("name"), in.Renew, in.Code)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, map[string]string{"message": english(msg)}, nil)
}
