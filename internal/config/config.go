// Package config loads and validates Mark's YAML configuration.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"mark/internal/connections"
	"mark/internal/guard"
	"mark/internal/policy"
)

// Account is one Claude account, identified by its Claude Code config directory.
type Account struct {
	// ConfigDir is passed to Claude Code as CLAUDE_CONFIG_DIR. Empty means Claude's default (~/.claude).
	ConfigDir string `yaml:"config_dir"`
}

// Claude configures how Claude Code is launched.
type Claude struct {
	Path            string             `yaml:"path"`
	DefaultAccount  string             `yaml:"default_account"`
	Accounts        map[string]Account `yaml:"accounts"`
	AllowedTools    []string           `yaml:"allowed_tools"`
	Model           string             `yaml:"model"`
	StylePromptFile string             `yaml:"style_prompt_file"`
}

// Chat configures how replies are delivered over WhatsApp.
type Chat struct {
	MaxMessageChars  int           `yaml:"max_message_chars"`
	MaxMessages      int           `yaml:"max_messages"`
	ProgressInterval time.Duration `yaml:"progress_interval"`
	MaxMessageAge    time.Duration `yaml:"max_message_age"`
	IdleTimeout      time.Duration `yaml:"idle_timeout"` // close the Claude process after this much silence
}

// Permissions configures the approval policy for Claude's tool calls.
type Permissions struct {
	Default policy.Level  `yaml:"default"` // level when no rule matches (default: allow)
	Timeout time.Duration `yaml:"timeout"` // unanswered approvals are denied after this
	Rules   []policy.Rule `yaml:"rules"`   // evaluated before the built-in rules
	// CodeGrace: after the owner or someone in the agenda confirms with their
	// authenticator, their next sensitive actions within this window don't ask
	// again (default 10m; negative asks every time).
	CodeGrace time.Duration `yaml:"code_grace"`
}

// Alerts configures notifications outside WhatsApp.
type Alerts struct {
	NtfyURL string `yaml:"ntfy_url"` // e.g. https://ntfy.sh/<long-random-topic>
}

// Voice configures speech-to-text and text-to-speech.
type Voice struct {
	WhisperCLI   string `yaml:"whisper_cli"`   // whisper-cli.exe (scripts/setup-voice.ps1 installs it)
	WhisperModel string `yaml:"whisper_model"` // ggml model file
	Language     string `yaml:"language"`      // transcription language, default "es"
	TTSVoice     string `yaml:"tts_voice"`     // edge-tts voice, e.g. es-MX-DaliaNeural; empty disables TTS
	Python       string `yaml:"python"`        // python with edge-tts, default "python"
	FFmpeg       string `yaml:"ffmpeg"`        // default: ffmpeg from PATH
	// IdleMinutes is how long whisper stays loaded after a voice note, so the next
	// one is fast; then it exits and frees the GPU. Default 3; -1 keeps it loaded.
	IdleMinutes int `yaml:"whisper_idle_minutes"`
}

// WhisperIdle is how long whisper-server outlives its last voice note (0 = forever).
func (v Voice) WhisperIdle() time.Duration {
	switch {
	case v.IdleMinutes < 0:
		return 0
	case v.IdleMinutes == 0:
		return 3 * time.Minute
	}
	return time.Duration(v.IdleMinutes) * time.Minute
}

// Terminal configures the terminals in Mark's window.
type Terminal struct {
	// Shell is the default shell for new tabs: pwsh, powershell, cmd, bash or a
	// path. Default: pwsh, then Windows PowerShell.
	Shell string `yaml:"shell"`
	// OwnPrompt keeps your shell's own prompt instead of Mark's blocks (the folder
	// on its own line above each command, as Warp shows it).
	OwnPrompt bool `yaml:"own_prompt"`
	// StartDir is where new terminals open. Default: ~/dev when it exists, else home.
	StartDir string `yaml:"start_dir"`
}

// TerminalStart is the folder new terminals open in.
func (c *Config) TerminalStart() string {
	home, _ := os.UserHomeDir()
	if d := c.Terminal.StartDir; d != "" {
		if strings.HasPrefix(d, "~") {
			d = filepath.Join(home, d[1:])
		}
		if st, err := os.Stat(d); err == nil && st.IsDir() {
			return d
		}
	}
	if d := filepath.Join(home, "dev"); dirExists(d) {
		return d
	}
	return home
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// Desktop configures talking to Mark at the PC.
type Desktop struct {
	Enabled bool   `yaml:"enabled"`
	Hotkey  string `yaml:"hotkey"` // tap: bar, hold: talk; default ctrl+alt+m
	Mic     string `yaml:"mic"`    // dshow microphone name; empty = first one
	// KeepRunning keeps Mark on after its window closes. By default Mark lives with
	// the window: opening it starts Mark, closing it stops Mark and every process it runs.
	KeepRunning bool `yaml:"keep_running"`
}

// Gmail configures the built-in multi-account Gmail tools.
type Gmail struct {
	Credentials string            `yaml:"credentials"` // Google OAuth "Desktop app" client JSON
	Accounts    map[string]string `yaml:"accounts"`    // alias → email
}

// Config is the root configuration.
type Config struct {
	// OwnerPhone is the only number Mark obeys: country code + number, digits only.
	OwnerPhone  string                   `yaml:"owner_phone"`
	OwnerName   string                   `yaml:"owner_name"` // how Mark refers to the owner when writing to others
	Contacts    map[string]string        `yaml:"contacts"`   // name → phone (digits, country code)
	Voice       Voice                    `yaml:"voice"`
	Desktop     Desktop                  `yaml:"desktop"`
	Terminal    Terminal                 `yaml:"terminal"`
	Connections []connections.Connection `yaml:"connections"`
	Gmail       Gmail                    `yaml:"gmail"`
	DataDir     string                   `yaml:"data_dir"`
	Claude      Claude                   `yaml:"claude"`
	Projects    map[string]string        `yaml:"projects"`
	// TeamFolders are the folders the owner can share with people in the agenda
	// (each one is a checkbox in their permissions). Default: the projects.
	TeamFolders []string `yaml:"team_folders"`
	// TeamNotes tells Mark, in sessions for people in the agenda, where the
	// team's work lives (GitHub organizations, Vercel teams...).
	TeamNotes      string      `yaml:"team_notes"`
	DefaultProject string      `yaml:"default_project"`
	Chat           Chat        `yaml:"chat"`
	Permissions    Permissions `yaml:"permissions"`
	Alerts         Alerts      `yaml:"alerts"`
	// Guard keeps Claude away from credentials and personal folders (package guard).
	Guard guard.Config `yaml:"guard"`

	path  string       // the file it was loaded from
	accMu sync.RWMutex // Claude.Accounts changes from the window while Mark runs
	// Connections change from the window too (team.go): read them with
	// ConnectionList once Mark runs.
	teamMu   sync.RWMutex
	appConns map[string]bool // made in the window (team.yaml)
}

// HomeDir returns Mark's default home directory (~/.mark).
func HomeDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".mark"), nil
}

// DefaultPath returns the default config location (~/.mark/config.yaml).
func DefaultPath() (string, error) {
	dir, err := HomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.yaml"), nil
}

// Load reads, normalizes and validates the config file at path.
func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	var cfg Config
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	if err := cfg.normalize(); err != nil {
		return nil, err
	}
	if err := cfg.loadTeam(); err != nil {
		return nil, err
	}
	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("invalid config %s: %w", path, err)
	}
	cfg.path = path
	return &cfg, nil
}

func (c *Config) normalize() error {
	c.OwnerPhone = NormalizePhone(c.OwnerPhone)
	contacts := make(map[string]string, len(c.Contacts))
	for name, phone := range c.Contacts {
		contacts[strings.ToLower(strings.TrimSpace(name))] = NormalizePhone(phone)
	}
	c.Contacts = contacts
	for _, p := range []*string{&c.Voice.WhisperCLI, &c.Voice.WhisperModel, &c.Gmail.Credentials} {
		v, err := expandHome(*p)
		if err != nil {
			return err
		}
		*p = v
	}

	if c.DataDir == "" {
		dir, err := HomeDir()
		if err != nil {
			return err
		}
		c.DataDir = dir
	}
	var err error
	if c.DataDir, err = expandHome(c.DataDir); err != nil {
		return err
	}
	if c.Claude.StylePromptFile, err = expandHome(c.Claude.StylePromptFile); err != nil {
		return err
	}
	for name, acc := range c.Claude.Accounts {
		if acc.ConfigDir, err = expandHome(acc.ConfigDir); err != nil {
			return err
		}
		c.Claude.Accounts[name] = acc
	}
	for name, dir := range c.Projects {
		if c.Projects[name], err = expandHome(dir); err != nil {
			return err
		}
	}
	for i, dir := range c.TeamFolders {
		if c.TeamFolders[i], err = expandHome(dir); err != nil {
			return err
		}
		c.TeamFolders[i] = filepath.Clean(c.TeamFolders[i])
	}

	if c.Chat.MaxMessageChars <= 0 {
		c.Chat.MaxMessageChars = 1200
	}
	if c.Chat.MaxMessages <= 0 {
		c.Chat.MaxMessages = 6
	}
	if c.Chat.ProgressInterval <= 0 {
		c.Chat.ProgressInterval = 20 * time.Second
	}
	if c.Chat.MaxMessageAge <= 0 {
		c.Chat.MaxMessageAge = 15 * time.Minute
	}
	if c.Chat.IdleTimeout <= 0 {
		c.Chat.IdleTimeout = 20 * time.Minute
	}
	if c.Permissions.Default == "" {
		c.Permissions.Default = policy.Allow
	}
	if c.Permissions.CodeGrace == 0 {
		c.Permissions.CodeGrace = 10 * time.Minute
	}
	if c.Permissions.Timeout <= 0 {
		c.Permissions.Timeout = 10 * time.Minute
	}
	return nil
}

func (c *Config) validate() error {
	var errs []error
	if c.OwnerPhone == "" || strings.Trim(c.OwnerPhone, "0123456789") != "" {
		errs = append(errs, errors.New("owner_phone must be digits only, with country code (e.g. 5215512345678)"))
	}
	if len(c.Claude.Accounts) == 0 {
		errs = append(errs, errors.New("claude.accounts must define at least one account"))
	} else if _, ok := c.Claude.Accounts[c.Claude.DefaultAccount]; !ok {
		errs = append(errs, fmt.Errorf("claude.default_account %q is not in claude.accounts", c.Claude.DefaultAccount))
	}
	if len(c.Projects) == 0 {
		errs = append(errs, errors.New("projects must define at least one project"))
	} else if _, ok := c.Projects[c.DefaultProject]; !ok {
		errs = append(errs, fmt.Errorf("default_project %q is not in projects", c.DefaultProject))
	}
	if err := connections.Validate(c.Connections); err != nil {
		errs = append(errs, err)
	}
	for _, conn := range c.Connections {
		for _, a := range conn.Accounts {
			if _, ok := c.Claude.Accounts[a]; !ok {
				errs = append(errs, fmt.Errorf("connection %q: unknown claude account %q", conn.Name, a))
			}
		}
	}
	for name, phone := range c.Contacts {
		if !IsPhone(phone) {
			errs = append(errs, fmt.Errorf("contact %q: %q is not a phone number with country code", name, phone))
		}
	}
	for _, dir := range c.TeamFolders {
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			errs = append(errs, fmt.Errorf("team_folders: %q is not a directory", dir))
		}
	}
	for name, dir := range c.Projects {
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			errs = append(errs, fmt.Errorf("project %q: directory %q does not exist", name, dir))
		}
	}
	return errors.Join(errs...)
}

// NormalizePhone strips +, spaces, dashes and parentheses.
func NormalizePhone(p string) string {
	return strings.NewReplacer("+", "", " ", "", "-", "", "(", "", ")", "").Replace(strings.TrimSpace(p))
}

// CanonicalPhone folds country-specific mobile prefixes WhatsApp may or may not
// use: Mexico 52 1 XXXXXXXXXX and Argentina 54 9 XXXXXXXXXX.
func CanonicalPhone(p string) string {
	p = NormalizePhone(p)
	switch {
	case len(p) == 13 && strings.HasPrefix(p, "521"):
		return "52" + p[3:]
	case len(p) == 13 && strings.HasPrefix(p, "549"):
		return "54" + p[3:]
	}
	return p
}

// IsPhone reports whether s looks like a phone number with country code.
func IsPhone(s string) bool {
	return len(s) >= 8 && strings.Trim(s, "0123456789") == ""
}

// FolderOptions are the folders that can be shared with people in the agenda,
// sorted: team_folders, or the projects' folders when it is empty.
func (c *Config) FolderOptions() []string {
	var out []string
	add := func(d string) {
		if d != "" && !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	for _, d := range c.TeamFolders {
		add(d)
	}
	if len(out) == 0 {
		for _, d := range c.Projects {
			add(filepath.Clean(d))
		}
	}
	slices.SortFunc(out, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	return out
}

// WorkFolders are the folders the owner's session can work in, by name: the
// shared folders (team_folders, named by their path under home: dev, dev/acme)
// when there are any, else the projects. A project that is also a shared folder
// keeps its project name.
func (c *Config) WorkFolders() map[string]string {
	if len(c.TeamFolders) == 0 {
		return c.Projects
	}
	byDir := map[string]string{}
	for name, dir := range c.Projects {
		byDir[strings.ToLower(filepath.Clean(dir))] = name
	}
	home, _ := os.UserHomeDir()
	out := map[string]string{}
	for _, dir := range c.TeamFolders {
		name := byDir[strings.ToLower(dir)]
		if name == "" {
			name = filepath.ToSlash(dir)
			if rel, err := filepath.Rel(home, dir); err == nil && home != "" && !strings.HasPrefix(rel, "..") {
				name = filepath.ToSlash(rel)
			}
		}
		out[name] = dir
	}
	return out
}

// ProjectDir finds a work folder or project by name.
func (c *Config) ProjectDir(name string) (string, bool) {
	if dir, ok := c.WorkFolders()[name]; ok {
		return dir, true
	}
	dir, ok := c.Projects[name]
	return dir, ok
}

// WorkFolderNames returns WorkFolders' names, sorted.
func (c *Config) WorkFolderNames() []string { return sortedKeys(c.WorkFolders()) }

// ContactNames returns contact names sorted alphabetically.
func (c *Config) ContactNames() []string { return sortedKeys(c.Contacts) }

// ProjectNames returns project names sorted alphabetically.
func (c *Config) ProjectNames() []string { return sortedKeys(c.Projects) }

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func expandHome(p string) (string, error) {
	if p != "~" && !strings.HasPrefix(p, "~/") && !strings.HasPrefix(p, `~\`) {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, p[1:]), nil
}
