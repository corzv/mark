// Package health tells Mark's window how its services and connections are doing.
// Checks that run other programs (gh, vercel, railway…) are cached for a few
// minutes and refreshed in the background, so the window never waits on them.
package health

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// States, from good to bad.
const (
	OK   = "ok"
	Warn = "warn"
	Bad  = "bad"
	Off  = "off"
)

// Action is something the window can offer next to a row. Mark runs it by ID only.
type Action struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	// Primary marks the one action the owner most likely wants.
	Primary bool `json:"primary,omitempty"`
}

// Service is one part of Mark.
type Service struct {
	// Key is stable and picks the window's icon; Name is what the owner reads.
	Key     string  `json:"key"`
	Name    string  `json:"name"`
	State   string  `json:"state"`
	Detail  string  `json:"detail"`
	Latency string  `json:"latency,omitempty"`
	Spark   []int   `json:"spark,omitempty"`
	Since   string  `json:"since,omitempty"`
	Action  *Action `json:"action,omitempty"`
}

// Connection is an outside account Mark works with.
type Connection struct {
	// Key is stable and picks the window's brand icon.
	Key string `json:"key"`
	// Group places it on the window's board: channel, dev or work.
	Group   string  `json:"group"`
	Name    string  `json:"name"`
	Icon    string  `json:"icon"`
	Account string  `json:"account"`
	Method  string  `json:"method"`
	State   string  `json:"state"`
	Text    string  `json:"text"`
	Action  *Action `json:"action,omitempty"`
	Checked string  `json:"checked,omitempty"`
	// Steps and Command tell the owner how to fix it; only set when it needs action.
	Steps   []string `json:"steps,omitempty"`
	Command string   `json:"command,omitempty"`
}

// Probe checks one outside account. It may run a program; it runs in the background.
type Probe struct {
	Key, Group, Name, Icon, Method string
	Check                          func(ctx context.Context) (state, account, text string)
	Action                         *Action
	// Steps and Command are shown while the check is not OK.
	Steps   []string
	Command string
}

func (p Probe) connection(state, account, text string) Connection {
	c := Connection{Key: p.Key, Group: p.Group, Name: p.Name, Icon: p.Icon, Method: p.Method, State: state, Account: account, Text: text}
	if state != OK {
		c.Action, c.Steps, c.Command = p.Action, p.Steps, p.Command
	}
	return c
}

// Checker caches probe results.
type Checker struct {
	probes []Probe
	every  time.Duration

	mu      sync.Mutex
	results map[string]Connection
	kick    chan struct{}
}

// NewChecker returns a checker that refreshes every interval.
func NewChecker(probes []Probe, every time.Duration) *Checker {
	c := &Checker{probes: probes, every: every, results: map[string]Connection{}, kick: make(chan struct{}, 1)}
	for _, p := range probes {
		c.results[p.Name] = p.connection(Off, "", "revisando")
	}
	return c
}

// Run refreshes the probes until ctx ends.
func (c *Checker) Run(ctx context.Context) {
	t := time.NewTicker(c.every)
	defer t.Stop()
	for {
		c.refresh(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-c.kick:
		}
	}
}

// Refresh asks for a new round of checks soon (after the owner fixed something).
func (c *Checker) Refresh() {
	select {
	case c.kick <- struct{}{}:
	default:
	}
}

func (c *Checker) refresh(ctx context.Context) {
	var wg sync.WaitGroup
	for _, p := range c.probes {
		wg.Add(1)
		go func(p Probe) {
			defer wg.Done()
			pctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			state, account, text := p.Check(pctx)
			conn := p.connection(state, account, text)
			conn.Checked = time.Now().Format("15:04")
			c.mu.Lock()
			c.results[p.Name] = conn
			c.mu.Unlock()
		}(p)
	}
	wg.Wait()
}

// Connections returns the latest results in probe order.
func (c *Checker) Connections() []Connection {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]Connection, 0, len(c.probes))
	for _, p := range c.probes {
		out = append(out, c.results[p.Name])
	}
	return out
}

// Output runs a program hidden and returns what it printed.
func Output(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	hide(cmd)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

var ghAccount = regexp.MustCompile(`account (\S+)`)

// GitHub checks the gh CLI login.
func GitHub(ctx context.Context) (string, string, string) {
	out, err := Output(ctx, "gh", "auth", "status")
	if err != nil {
		if isMissing(err) {
			return Off, "", "gh no está instalado"
		}
		return Bad, "", "falta iniciar sesión"
	}
	acc := ""
	if m := ghAccount.FindStringSubmatch(out); m != nil {
		acc = m[1]
	}
	return OK, acc, "conectado"
}

// CLIWhoami checks a CLI that prints the signed-in user (vercel, railway).
func CLIWhoami(name string, args ...string) func(ctx context.Context) (string, string, string) {
	return func(ctx context.Context) (string, string, string) {
		out, err := Output(ctx, name, args...)
		if err != nil {
			if isMissing(err) {
				return Off, "", name + " no está instalado"
			}
			return Bad, "", "falta iniciar sesión"
		}
		return OK, lastLine(out), "conectado"
	}
}

// Supabase checks for the CLI's access token.
func Supabase(ctx context.Context) (string, string, string) {
	if os.Getenv("SUPABASE_ACCESS_TOKEN") != "" {
		return OK, "token", "conectado"
	}
	home, _ := os.UserHomeDir()
	if _, err := os.Stat(filepath.Join(home, ".supabase", "access-token")); err == nil {
		return OK, "", "conectado"
	}
	if _, err := exec.LookPath("supabase"); err != nil {
		return Off, "", "supabase no está instalado"
	}
	return Bad, "", "falta iniciar sesión"
}

func isMissing(err error) bool {
	var ee *exec.Error
	return errors.As(err, &ee)
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	l := strings.TrimSpace(lines[len(lines)-1])
	l = strings.TrimPrefix(l, "Logged in as ")
	l = strings.TrimPrefix(l, "> ")
	if f := strings.Fields(l); len(f) > 0 {
		l = f[0] // drop greetings and emoji after the name
	}
	if len(l) > 40 {
		l = l[:40]
	}
	return l
}
