// Package console is Mark's window: the ASCII banner, a status summary and a live
// feed of messages and tool calls. It only reads Mark's files, so closing it never
// stops Mark.
package console

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"mark/internal/claude"
	"mark/internal/config"
)

// ANSI styles.
const (
	reset = "\x1b[0m"
	bold  = "\x1b[1m"
	dim   = "\x1b[2m"
	gray  = "\x1b[90m"
	white = "\x1b[97m"
	green = "\x1b[32m"
	red   = "\x1b[31m"
	cyan  = "\x1b[36m"
	amber = "\x1b[33m"
)

var mascot = []string{
	"      ·)) ● ((·",
	"           │",
	"   ╭───────┴───────╮",
	"   │  ▐██▌   ▐██▌  │╭───────╮",
	"   │               ││ • • • │",
	"   ╰───────────────╯╰┬──────╯",
}

var word = []string{
	"███╗   ███╗ █████╗ ██████╗ ██╗  ██╗",
	"████╗ ████║██╔══██╗██╔══██╗██║ ██╔╝",
	"██╔████╔██║███████║██████╔╝█████╔╝",
	"██║╚██╔╝██║██╔══██║██╔══██╗██╔═██╗",
	"██║ ╚═╝ ██║██║  ██║██║  ██║██║  ██╗",
	"╚═╝     ╚═╝╚═╝  ╚═╝╚═╝  ╚═╝╚═╝  ╚═╝",
}

const mWidth = 11 // runes of the "M" in each word line

// Banner returns the logo; with color, the mascot and the M are gray like the brand.
func Banner(color bool) string {
	pad := 0
	for _, m := range mascot {
		pad = max(pad, len([]rune(m)))
	}
	pad += 3
	var sb strings.Builder
	sb.WriteString("\n")
	for i := range word {
		m := []rune(mascot[i])
		line := string(m) + strings.Repeat(" ", pad-len(m))
		w := []rune(word[i])
		if color {
			sb.WriteString(gray + line + string(w[:mWidth]) + bold + white + string(w[mWidth:]) + reset + "\n")
		} else {
			sb.WriteString(line + string(w) + "\n")
		}
	}
	tag := strings.Repeat(" ", pad) + "SYSTEM ONLINE... AT YOUR SERVICE."
	if color {
		tag = bold + tag + reset
	}
	sb.WriteString("\n" + tag + "\n")
	return sb.String()
}

// Status is written by the running Mark to run/status.json.
type Status struct {
	PID       int       `json:"pid"`
	StartedAt time.Time `json:"started_at"`
	WhatsApp  string    `json:"whatsapp"` // connecting | waiting_qr | connected | disconnected | logged_out
	UpdatedAt time.Time `json:"updated_at"`
}

// StatusPath is where Mark keeps its status.
func StatusPath(dataDir string) string { return filepath.Join(dataDir, "run", "status.json") }

// WriteStatus saves st atomically.
func WriteStatus(dataDir string, st Status) error {
	st.UpdatedAt = time.Now()
	raw, _ := json.MarshalIndent(st, "", "  ")
	p := StatusPath(dataDir)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func readStatus(dataDir string) (Status, bool) {
	var st Status
	raw, err := os.ReadFile(StatusPath(dataDir))
	if err != nil || json.Unmarshal(raw, &st) != nil {
		return st, false
	}
	return st, true
}

// Run draws the window and follows Mark's activity until ctx ends.
func Run(ctx context.Context, cfg *config.Config, out io.Writer) error {
	enableANSI()
	setTitle("Mark")
	fmt.Fprint(out, Banner(true))

	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(cfg.DataDir, "mark.db"))+"?mode=ro&_pragma=busy_timeout(3000)")
	if err != nil {
		return err
	}
	defer db.Close()

	kv := func(key, def string) string {
		var v string
		if db.QueryRow(`SELECT value FROM kv WHERE key = ?`, key).Scan(&v) != nil || v == "" {
			return def
		}
		return v
	}
	_, totpErr := os.Stat(filepath.Join(cfg.DataDir, "totp.key"))
	approvals := green + "●" + reset + " authenticator on"
	if totpErr != nil {
		approvals = amber + "●" + reset + " authenticator not set"
	}
	alerts := "alerts in log only"
	if cfg.Alerts.NtfyURL != "" {
		alerts = "alerts via ntfy"
	}
	voice := gray + "○" + reset + " off"
	if cfg.Desktop.Enabled {
		hk := cfg.Desktop.Hotkey
		if hk == "" {
			hk = "ctrl+alt+m"
		}
		voice = green + "●" + reset + " hold " + strings.ToUpper(hk)
	}
	rule := gray + "  " + strings.Repeat("─", 66) + reset
	fmt.Fprintln(out)
	fmt.Fprintln(out, rule)
	row := func(k, v string) { fmt.Fprintf(out, "  %s%-11s%s %s\n", gray, k, reset, v) }
	row("Claude", green+"●"+reset+" "+kv("account", cfg.Claude.DefaultAccount)+" · project "+kv("project", cfg.DefaultProject))
	row("Voice", voice)
	row("Approvals", approvals+" · "+alerts)
	row("Data", cfg.DataDir)
	fmt.Fprintln(out, rule)
	fmt.Fprintln(out, dim+"  You can close this window at any time: Mark keeps running in the background."+reset)
	fmt.Fprintln(out, dim+"  Reopen it from the Start menu (Mark) or with: mark console"+reset)
	fmt.Fprintln(out)

	f := &feed{db: db, out: out}
	f.seek()
	var lastWA, lastAlive string
	paused := ""
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		st, ok := readStatus(cfg.DataDir)
		alive := ok && processAlive(st.PID)
		aliveState := fmt.Sprint(alive, st.PID)
		if aliveState != lastAlive {
			lastAlive = aliveState
			if alive {
				f.event(green+"●"+reset, fmt.Sprintf("Mark running (PID %d, since %s)", st.PID, st.StartedAt.Local().Format("15:04")))
			} else {
				f.event(red+"○"+reset, "Mark is not running; the supervisor restarts it automatically")
			}
		}
		if alive && st.WhatsApp != lastWA {
			lastWA = st.WhatsApp
			f.event(waIcon(st.WhatsApp), "WhatsApp "+waText(st.WhatsApp))
		}
		if p := kv("paused", ""); p != paused {
			if p == "1" {
				f.event(red+"■"+reset, "Kill switch on: Mark is paused until /start")
			} else if paused == "1" {
				f.event(green+"▶"+reset, "Resumed")
			}
			paused = p
		}
		f.poll()
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

func waIcon(s string) string {
	switch s {
	case "connected":
		return green + "●" + reset
	case "logged_out":
		return red + "●" + reset
	}
	return amber + "●" + reset
}

func waText(s string) string {
	switch s {
	case "connected":
		return "connected"
	case "waiting_qr":
		return "waiting for the QR scan (see the page that opened)"
	case "disconnected":
		return "disconnected, reconnecting…"
	case "logged_out":
		return "logged out: delete whatsapp.db and restart to link again"
	}
	return "connecting…"
}

// feed prints new messages and tool calls from mark.db.
type feed struct {
	db              *sql.DB
	out             io.Writer
	lastMsg, lastTl int64
}

func (f *feed) seek() {
	// Start from the last few messages so the window isn't empty.
	_ = f.db.QueryRow(`SELECT COALESCE(MAX(id), 0) - 6 FROM messages`).Scan(&f.lastMsg)
	_ = f.db.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM tool_events`).Scan(&f.lastTl)
}

type item struct {
	ts   int64
	line string
}

func (f *feed) poll() {
	var items []item
	if rows, err := f.db.Query(`SELECT id, ts, direction, body FROM messages WHERE id > ? ORDER BY id`, f.lastMsg); err == nil {
		for rows.Next() {
			var id, ts int64
			var dir, body string
			if rows.Scan(&id, &ts, &dir, &body) == nil {
				f.lastMsg = id
				items = append(items, item{ts, messageLine(dir, body)})
			}
		}
		rows.Close()
	}
	if rows, err := f.db.Query(`SELECT id, ts, tool, input FROM tool_events WHERE id > ? ORDER BY id`, f.lastTl); err == nil {
		for rows.Next() {
			var id, ts int64
			var tool, input string
			if rows.Scan(&id, &ts, &tool, &input) == nil {
				f.lastTl = id
				items = append(items, item{ts, gray + "  ⚙ " + claude.SummarizeTool(tool, json.RawMessage(input)) + reset})
			}
		}
		rows.Close()
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].ts < items[j].ts })
	for _, it := range items {
		fmt.Fprintf(f.out, "%s%s%s %s\n", gray, time.Unix(it.ts, 0).Format("15:04"), reset, it.line)
	}
}

func (f *feed) event(icon, text string) {
	fmt.Fprintf(f.out, "%s%s%s %s %s\n", gray, time.Now().Format("15:04"), reset, icon, text)
}

func messageLine(dir, body string) string {
	text := claude.Truncate(strings.Join(strings.Fields(body), " "), 110)
	switch dir {
	case "in":
		return cyan + "←" + reset + " " + text
	case "spoken":
		return amber + "♪" + reset + " " + text
	}
	return white + "→" + reset + " " + text
}
