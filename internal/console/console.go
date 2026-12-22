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

// Logo is "Mark" in the figlet slant font, the style of the original M.A.R.K.
var Logo = []string{
	"    __  ___           __  ",
	"   /  |/  /___ ______/ /__",
	"  / /|_/ / __ `/ ___/ //_/",
	" / /  / / /_/ / /  / ,<   ",
	"/_/  /_/\\__,_/_/  /_/|_|  ",
}

const indent = "   "

// Banner returns the ASCII logo and tagline.
func Banner(color bool) string {
	var sb strings.Builder
	sb.WriteString("\n")
	for _, l := range Logo {
		if color {
			sb.WriteString(indent + bold + white + l + reset + "\n")
		} else {
			sb.WriteString(indent + l + "\n")
		}
	}
	tag := indent + "personal assistant // system online"
	if color {
		tag = gray + tag + reset
	}
	sb.WriteString("\n" + tag + "\n")
	return sb.String()
}

// boot draws a short "Starting [####....]" bar, like the original M.A.R.K.
func boot(out io.Writer) {
	const width = 46
	for i := 0; i <= width; i++ {
		bar := strings.Repeat("#", i) + strings.Repeat(".", width-i)
		fmt.Fprintf(out, "\r%s%sStarting%s [%s] %3d%%", indent, gray, reset, bar, i*100/width)
		time.Sleep(18 * time.Millisecond)
	}
	fmt.Fprint(out, "\n")
}

// StopFlag is the file that tells Mark's supervisor (scripts/start-mark.ps1) not
// to restart Mark; the supervisor removes it when it starts again.
func StopFlag() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".mark", "stop")
}

// RestartFlag is the file that tells the supervisor to start Mark again at once.
func RestartFlag() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".mark", "restart")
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
	fmt.Fprintln(out)
	boot(out)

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
	approvals := "authenticator on"
	if _, err := os.Stat(filepath.Join(cfg.DataDir, "totp.key")); err != nil {
		approvals = "authenticator NOT set"
	}
	if cfg.Alerts.NtfyURL != "" {
		approvals += ", alerts via ntfy"
	} else {
		approvals += ", alerts in log only"
	}
	voice := "off"
	if cfg.Desktop.Enabled {
		voice = "hold " + orDefault(cfg.Desktop.Hotkey, "ctrl+alt+m")
	}

	const boxW = 60
	edge := indent + gray + "+" + strings.Repeat("-", boxW) + "+" + reset
	row := func(k, v string) {
		cell := fmt.Sprintf(" %-10s %s", k, v)
		if r := []rune(cell); len(r) > boxW {
			cell = string(r[:boxW-1]) + "~"
		}
		fmt.Fprintf(out, "%s%s|%s%s%s|%s\n", indent, gray, reset, cell+strings.Repeat(" ", boxW-len([]rune(cell))), gray, reset)
	}
	fmt.Fprintln(out)
	fmt.Fprintln(out, edge)
	row("claude", kv("account", cfg.Claude.DefaultAccount)+" @ "+kv("project", cfg.DefaultProject))
	row("voice", voice)
	row("approvals", approvals)
	row("data", cfg.DataDir)
	fmt.Fprintln(out, edge)
	fmt.Fprintln(out, indent+gray+"> close this window anytime. mark keeps running in the background."+reset)
	fmt.Fprintln(out, indent+gray+"> reopen it: start menu \"Mark\" or `mark console`"+reset)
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
				f.event(okTag, fmt.Sprintf("mark running (pid %d, since %s)", st.PID, st.StartedAt.Local().Format("15:04")))
			} else {
				f.event(failTag, "mark is not running; the supervisor restarts it automatically")
			}
		}
		if alive && st.WhatsApp != lastWA {
			lastWA = st.WhatsApp
			f.event(waTag(st.WhatsApp), "whatsapp "+waText(st.WhatsApp))
		}
		if p := kv("paused", ""); p != paused {
			if p == "1" {
				f.event(failTag, "kill switch on: mark is paused until /start")
			} else if paused == "1" {
				f.event(okTag, "resumed")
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

var (
	okTag   = "[" + green + " ok " + reset + "]"
	warnTag = "[" + amber + "warn" + reset + "]"
	failTag = "[" + red + "fail" + reset + "]"
)

func waTag(s string) string {
	switch s {
	case "connected":
		return okTag
	case "logged_out":
		return failTag
	}
	return warnTag
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func waText(s string) string {
	switch s {
	case "connected":
		return "connected"
	case "waiting_qr":
		return "waiting for the qr scan (see the page that opened)"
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
				items = append(items, item{ts, gray + " *  " + claude.SummarizeTool(tool, json.RawMessage(input)) + reset})
			}
		}
		rows.Close()
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].ts < items[j].ts })
	for _, it := range items {
		fmt.Fprintf(f.out, "%s%s[%s]%s %s\n", indent, gray, time.Unix(it.ts, 0).Format("15:04"), reset, it.line)
	}
}

func (f *feed) event(icon, text string) {
	fmt.Fprintf(f.out, "%s%s[%s]%s %s %s\n", indent, gray, time.Now().Format("15:04"), reset, icon, text)
}

func messageLine(dir, body string) string {
	text := claude.Truncate(strings.Join(strings.Fields(body), " "), 110)
	switch dir {
	case "in":
		return cyan + "<< " + reset + " " + text
	case "spoken":
		return amber + "~~ " + reset + " " + text
	}
	return bold + white + ">> " + reset + " " + text
}
