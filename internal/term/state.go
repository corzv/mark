package term

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Mark remembers the open terminals, as Warp does: which tabs there were (their
// folder, shell, title, Claude session) and what they showed, so after Mark
// restarts (an update, a reboot) the window opens them again where they were,
// with their earlier output above. Nothing runs in between: the shells start
// fresh, and Claude Code resumes its session. Closing a tab forgets it.
//
// It also counts the folders you work in (how often, how lately) to offer the
// ones you use most.

// SavedTab is a terminal to open again.
type SavedTab struct {
	Key     string `json:"key"` // names its saved output
	Kind    string `json:"kind"`
	Shell   string `json:"shell,omitempty"`
	Cwd     string `json:"cwd"`
	Title   string `json:"title"`
	Claude  string `json:"claude,omitempty"`
	Account string `json:"account,omitempty"`
	// ClaudeDir is a shell tab's CLAUDE_CONFIG_DIR, given back when it reopens.
	ClaudeDir string    `json:"claudeDir,omitempty"`
	Color     string    `json:"color,omitempty"`
	Pinned    bool      `json:"pinned,omitempty"`
	Saved     time.Time `json:"saved"`
}

// listedBefore is the tab list's order: pinned first, then as arranged.
func listedBefore(a, b Info) bool {
	if a.Pinned != b.Pinned {
		return a.Pinned
	}
	if a.Order != b.Order {
		return a.Order < b.Order
	}
	return idLess(a.ID, b.ID)
}

// Dir is a folder you worked in.
type Dir struct {
	Path  string    `json:"path"`
	Count int       `json:"count"`
	Last  time.Time `json:"last"`
	Score float64   `json:"score"`
}

type state struct {
	Tabs    []SavedTab      `json:"tabs"`
	Dirs    map[string]*Dir `json:"dirs"`
	LastCwd string          `json:"lastCwd"`
}

const (
	keptOutput = 256 << 10 // the output kept per tab for next time
	maxDirs    = 300
)

func (m *Manager) stateDir() string { return filepath.Join(m.DataDir, "terminals") }

func (m *Manager) loadState() {
	m.st = state{Dirs: map[string]*Dir{}}
	b, err := os.ReadFile(filepath.Join(m.stateDir(), "state.json"))
	if err != nil {
		return
	}
	if json.Unmarshal(b, &m.st) != nil || m.st.Dirs == nil {
		m.st = state{Dirs: map[string]*Dir{}}
	}
}

// saveLater writes the state soon (events come in bursts). Callers hold m.mu.
func (m *Manager) saveLater() {
	if m.saveTimer != nil || m.DataDir == "" {
		return
	}
	m.saveTimer = time.AfterFunc(1500*time.Millisecond, func() {
		m.mu.Lock()
		m.saveTimer = nil
		m.mu.Unlock()
		m.saveState()
	})
}

// saveState writes which tabs are open, in order, and the folder counts.
func (m *Manager) saveState() {
	if m.DataDir == "" {
		return
	}
	m.mu.Lock()
	if m.restoring {
		m.mu.Unlock()
		return
	}
	all := make([]*Session, 0, len(m.terms))
	for _, s := range m.terms {
		all = append(all, s)
	}
	m.mu.Unlock()
	sort.Slice(all, func(i, j int) bool { return listedBefore(all[i].Info(), all[j].Info()) })
	var tabs []SavedTab
	for _, s := range all {
		in := s.Info()
		if in.State == StateExited {
			continue
		}
		tabs = append(tabs, SavedTab{Key: s.key, Kind: in.Kind, Shell: in.Shell, Cwd: in.Cwd, Title: in.Title,
			Claude: in.Claude, Account: in.Account, ClaudeDir: in.ClaudeDir, Color: in.Color, Pinned: in.Pinned, Saved: time.Now()})
	}
	m.mu.Lock()
	m.st.Tabs = tabs
	b, _ := json.MarshalIndent(m.st, "", "  ")
	m.mu.Unlock()
	_ = os.MkdirAll(m.stateDir(), 0o700)
	tmp := filepath.Join(m.stateDir(), "state.json.tmp")
	if os.WriteFile(tmp, b, 0o600) == nil {
		_ = os.Rename(tmp, filepath.Join(m.stateDir(), "state.json"))
	}
}

// keepOutput saves the output of shells that printed something since the last
// time. Run every few seconds: Mark can be stopped hard (an update), with no
// chance to save at the end.
func (m *Manager) keepOutput() {
	m.mu.Lock()
	all := make([]*Session, 0, len(m.terms))
	for _, s := range m.terms {
		all = append(all, s)
	}
	m.mu.Unlock()
	for _, s := range all {
		s.mu.Lock()
		// What the window drew (lines that replay anywhere). Raw console output
		// moves the cursor around a screen of one size, so it doesn't.
		changed := s.shownSeq != s.savedSeq && s.in.Kind != "claude"
		var out []byte
		if changed {
			s.savedSeq = s.shownSeq
			n := min(len(s.shown), keptOutput)
			out = s.shown[len(s.shown)-n:]
		}
		s.mu.Unlock()
		if changed {
			_ = os.MkdirAll(m.stateDir(), 0o700)
			_ = os.WriteFile(filepath.Join(m.stateDir(), s.key+".out"), out, 0o600)
		}
	}
}

// forget drops a tab closed on purpose: it is not opened again.
func (m *Manager) forget(s *Session) {
	_ = os.Remove(filepath.Join(m.stateDir(), s.key+".out"))
	m.mu.Lock()
	m.saveLater()
	m.mu.Unlock()
}

// Saved lists the tabs open when Mark last ran.
func (m *Manager) Saved() []SavedTab {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]SavedTab(nil), m.st.Tabs...)
}

// RestoreSpec turns a saved shell tab into what reopens it: its folder and
// shell, and its earlier output above, under a line with when it was.
func (m *Manager) RestoreSpec(t SavedTab, cols, rows int) Spec {
	spec := Spec{Kind: t.Kind, Shell: t.Shell, Cwd: t.Cwd, Title: t.Title, Cols: cols, Rows: rows, Claude: t.Claude, Account: t.Account, Color: t.Color, Pinned: t.Pinned}
	if st, err := os.Stat(t.Cwd); err != nil || !st.IsDir() {
		spec.Cwd = "" // the folder is gone: the start folder
	}
	if t.Kind == "claude" {
		if a, ok := strings.CutPrefix(spec.Title, "claude · "); ok { // titles saved before 2026-12-21
			spec.Title = "claude (" + a + ")"
		}
		return spec
	}
	// The tab reopens on the Claude account it had, as your account command set it.
	if t.Account != "" && t.Account != "default" {
		spec.ClaudeDir = t.ClaudeDir
		spec.Env = append(spec.Env, "CLAUDE_ACCOUNT="+t.Account)
		if t.ClaudeDir != "" {
			spec.Env = append(spec.Env, "CLAUDE_CONFIG_DIR="+t.ClaudeDir)
		}
	}
	prev, err := os.ReadFile(filepath.Join(m.stateDir(), t.Key+".out"))
	if err == nil && len(bytes.TrimSpace(prev)) > 0 {
		spec.Prev = earlierOutput(prev, t.Saved)
	}
	return spec
}

// FinishRestore forgets the saved tabs once they are open again (each one now
// saves under its new key).
func (m *Manager) FinishRestore(old []SavedTab) {
	for _, t := range old {
		_ = os.Remove(filepath.Join(m.stateDir(), t.Key+".out"))
	}
	m.mu.Lock()
	m.restoring = false
	m.saveLater()
	m.mu.Unlock()
}

// BeginRestore holds saving while the tabs open again, so the half-open set
// doesn't replace the saved one.
func (m *Manager) BeginRestore() {
	m.mu.Lock()
	m.restoring = true
	m.mu.Unlock()
}

var trailingMoves = regexp.MustCompile("(?:\x1b\\[[0-9;]*[ABCDHfGdm]|[\r\n\t ])+$")

var timingMarks = regexp.MustCompile("\x1b\\]133;[CD](;[^\x07\x1b]*)?(\x07|\x1b\\\\)")

// earlierOutput prepares saved output to show above a new shell: without the
// command timing marks (their durations would be measured again, as zero), and
// closed by a line saying when it was. The window pushes it into the scrollback
// (it knows its own height) before the new console clears its screen.
func earlierOutput(prev []byte, when time.Time) []byte {
	prev = timingMarks.ReplaceAll(prev, nil)
	// The window's copy ends by moving the cursor back to where it was (and
	// over empty lines): drop that, or what follows lands mid-way.
	prev = trailingMoves.ReplaceAll(prev, nil)
	// A visible cursor and plain colors after it. (No alternate-screen exit: it
	// also restores a saved cursor, which would land the label mid-way.)
	tail := "\x1b[?25h\x1b[0m"
	label := fmt.Sprintf("Earlier session, %s", when.Local().Format("2 Jan 15:04"))
	out := append(prev, tail...)
	return append(out, "\r\n\r\n\x1b[38;5;242m── "+label+" ──\x1b[0m\r\n"...)
}

// visit counts a folder the shell went to.
func (m *Manager) visit(dir string) {
	if dir == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	key := strings.ToLower(dir)
	d := m.st.Dirs[key]
	if d == nil {
		d = &Dir{Path: dir}
		m.st.Dirs[key] = d
	}
	d.Count++
	d.Last = time.Now()
	m.st.LastCwd = dir
	if len(m.st.Dirs) > maxDirs {
		m.pruneDirsLocked()
	}
	m.saveLater()
}

func (m *Manager) pruneDirsLocked() {
	all := m.dirsLocked(0)
	keep := map[string]*Dir{}
	for _, d := range all[:min(len(all), maxDirs*3/4)] {
		keep[strings.ToLower(d.Path)] = m.st.Dirs[strings.ToLower(d.Path)]
	}
	m.st.Dirs = keep
}

// frecency is how zoxide ranks folders: how often, weighted by how lately.
func frecency(d *Dir, now time.Time) float64 {
	age := now.Sub(d.Last)
	w := 0.25
	switch {
	case age < time.Hour:
		w = 4
	case age < 24*time.Hour:
		w = 2
	case age < 7*24*time.Hour:
		w = 0.5
	}
	return math.Round(float64(d.Count)*w*100) / 100
}

// Dirs are the folders you work in most, best first (n = 0: all).
func (m *Manager) Dirs(n int) []Dir {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.dirsLocked(n)
}

func (m *Manager) dirsLocked(n int) []Dir {
	now := time.Now()
	out := make([]Dir, 0, len(m.st.Dirs))
	for _, d := range m.st.Dirs {
		c := *d
		c.Score = frecency(d, now)
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	if n > 0 && len(out) > n {
		out = out[:n]
	}
	return out
}

// startDir is where a terminal opens when nothing says where: the configured
// folder, else the last one you were in (Warp's "previous session's
// directory"), else home.
func (m *Manager) startDir() string {
	if m.StartDir != "" && isDir(m.StartDir) {
		return m.StartDir
	}
	m.mu.Lock()
	last := m.st.LastCwd
	m.mu.Unlock()
	if last != "" && isDir(last) {
		return last
	}
	home, _ := os.UserHomeDir()
	return home
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func newKey() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func idLess(a, b string) bool {
	if len(a) != len(b) {
		return len(a) < len(b)
	}
	return a < b
}
