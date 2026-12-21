package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Claude accounts can be added and removed while Mark runs (from the window), so
// they are read through these methods, never from Claude.Accounts directly.

// Account returns the named account.
func (c *Config) Account(name string) (Account, bool) {
	c.accMu.RLock()
	defer c.accMu.RUnlock()
	a, ok := c.Claude.Accounts[name]
	return a, ok
}

// AccountNames returns account names sorted alphabetically.
func (c *Config) AccountNames() []string {
	c.accMu.RLock()
	defer c.accMu.RUnlock()
	return sortedKeys(c.Claude.Accounts)
}

// AccountDirs returns every account's Claude config directory ("" for Claude's default).
func (c *Config) AccountDirs() map[string]string {
	c.accMu.RLock()
	defer c.accMu.RUnlock()
	out := make(map[string]string, len(c.Claude.Accounts))
	for n, a := range c.Claude.Accounts {
		out[n] = a.ConfigDir
	}
	return out
}

// Path is the file the config was loaded from.
func (c *Config) Path() string { return c.path }

var accountName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// ValidAccountName reports whether name can be an account name (lowercase, digits, - and _).
func ValidAccountName(name string) bool { return accountName.MatchString(name) }

// AddAccount adds a Claude account to config.yaml and to the running config. dir
// is its Claude config directory, written as given (~ allowed); empty means
// ~/.claude-NAME. Only the account's two lines are added: comments and layout stay.
func (c *Config) AddAccount(name, dir string) error {
	if !ValidAccountName(name) {
		return errors.New("the name goes in lower case, without spaces (letters, numbers, - and _)")
	}
	if _, ok := c.Account(name); ok {
		return fmt.Errorf("the account %q already exists", name)
	}
	if dir == "" {
		dir = "~/.claude-" + name
	}
	abs, err := expandHome(dir)
	if err != nil {
		return err
	}
	for n, d := range c.AccountDirs() {
		if d != "" && strings.EqualFold(filepath.Clean(d), filepath.Clean(abs)) {
			return fmt.Errorf("that folder already belongs to the account %q", n)
		}
	}
	if c.path != "" {
		if err := editFile(c.path, func(lines []string) ([]string, error) { return insertAccount(lines, name, dir) }, name, true); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return err
	}
	c.accMu.Lock()
	c.Claude.Accounts[name] = Account{ConfigDir: abs}
	c.accMu.Unlock()
	return nil
}

// RemoveAccount takes an account out of config.yaml and the running config. Its
// Claude directory (and login) stays on disk.
func (c *Config) RemoveAccount(name string) error {
	if _, ok := c.Account(name); !ok {
		return fmt.Errorf("there is no account %q", name)
	}
	if name == c.Claude.DefaultAccount {
		return errors.New("it is the config's default account (claude.default_account)")
	}
	for _, conn := range c.ConnectionList() {
		for _, a := range conn.Accounts {
			if a == name {
				return fmt.Errorf("the connection %q uses it", conn.Name)
			}
		}
	}
	if c.path != "" {
		if err := editFile(c.path, func(lines []string) ([]string, error) { return deleteAccount(lines, name) }, name, false); err != nil {
			return err
		}
	}
	c.accMu.Lock()
	delete(c.Claude.Accounts, name)
	c.accMu.Unlock()
	return nil
}

// editFile applies edit to the config's lines, checks that the result still
// parses with the account present (or gone), keeps a .bak and swaps the file.
func editFile(path string, edit func([]string) ([]string, error), name string, want bool) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	nl := "\n"
	if strings.Contains(string(raw), "\r\n") {
		nl = "\r\n"
	}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	out, err := edit(lines)
	if err != nil {
		return err
	}
	next := strings.Join(out, "\n")
	var check struct {
		Claude struct {
			Accounts map[string]Account `yaml:"accounts"`
		} `yaml:"claude"`
	}
	if err := yaml.Unmarshal([]byte(next), &check); err != nil {
		return fmt.Errorf("could not edit the config without breaking it: %w", err)
	}
	if _, ok := check.Claude.Accounts[name]; ok != want {
		return errors.New("could not edit the config: check claude.accounts by hand")
	}
	if err := os.WriteFile(path+".bak", raw, 0o600); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strings.ReplaceAll(next, "\n", nl)), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func indentOf(l string) int { return len(l) - len(strings.TrimLeft(l, " ")) }

func blankOrComment(l string) bool {
	t := strings.TrimSpace(l)
	return t == "" || strings.HasPrefix(t, "#")
}

// keyLine reports whether l is "key:" (optionally with a trailing comment) at indent.
func keyLine(l string, indent int, key string) bool {
	if indentOf(l) != indent {
		return false
	}
	t := strings.TrimSpace(l)
	rest, ok := strings.CutPrefix(t, key+":")
	if !ok {
		return false
	}
	rest = strings.TrimSpace(rest)
	return rest == "" || strings.HasPrefix(rest, "#")
}

// accountsBlock finds claude.accounts: the line of "accounts:", its indent and the
// last line of its children (== start when it has none).
func accountsBlock(lines []string) (start, indent, end int, err error) {
	claude := -1
	for i, l := range lines {
		if keyLine(l, 0, "claude") {
			claude = i
			break
		}
	}
	if claude < 0 {
		return 0, 0, 0, errors.New("could not find claude: in the config")
	}
	start = -1
	for i := claude + 1; i < len(lines); i++ {
		l := lines[i]
		if blankOrComment(l) {
			continue
		}
		if indentOf(l) == 0 {
			break
		}
		if t := strings.TrimSpace(l); strings.HasPrefix(t, "accounts:") {
			if !keyLine(l, indentOf(l), "accounts") {
				return 0, 0, 0, errors.New("claude.accounts is written on one line: split it into several to edit it from the app")
			}
			start, indent = i, indentOf(l)
			break
		}
	}
	if start < 0 {
		return 0, 0, 0, errors.New("could not find claude.accounts in the config")
	}
	end = start
	for i := start + 1; i < len(lines); i++ {
		if blankOrComment(lines[i]) {
			continue
		}
		if indentOf(lines[i]) <= indent {
			break
		}
		end = i
	}
	return start, indent, end, nil
}

func insertAccount(lines []string, name, dir string) ([]string, error) {
	start, indent, end, err := accountsBlock(lines)
	if err != nil {
		return nil, err
	}
	child, prop := indent+2, indent+4
	for i := start + 1; i <= end; i++ {
		if !blankOrComment(lines[i]) {
			child = indentOf(lines[i])
			if i+1 <= end && !blankOrComment(lines[i+1]) && indentOf(lines[i+1]) > child {
				prop = indentOf(lines[i+1])
			} else {
				prop = child + 2
			}
			break
		}
	}
	add := []string{strings.Repeat(" ", child) + name + ":", strings.Repeat(" ", prop) + "config_dir: " + yamlScalar(dir)}
	out := append([]string{}, lines[:end+1]...)
	out = append(out, add...)
	return append(out, lines[end+1:]...), nil
}

func deleteAccount(lines []string, name string) ([]string, error) {
	start, _, end, err := accountsBlock(lines)
	if err != nil {
		return nil, err
	}
	for i := start + 1; i <= end; i++ {
		l := lines[i]
		if blankOrComment(l) || !keyLine(l, indentOf(l), name) {
			continue
		}
		j := i + 1
		for j <= end && (blankOrComment(lines[j]) || indentOf(lines[j]) > indentOf(l)) {
			j++
		}
		for j-1 > i && blankOrComment(lines[j-1]) { // leave the comments of the next account in place
			j--
		}
		return append(append([]string{}, lines[:i]...), lines[j:]...), nil
	}
	return nil, fmt.Errorf("could not find the account %q in the config", name)
}

var plainScalar = regexp.MustCompile(`^[A-Za-z0-9~/._-]+$`)

// yamlScalar writes s plain when that is safe, else double-quoted.
func yamlScalar(s string) string {
	if plainScalar.MatchString(s) {
		return s
	}
	b, _ := json.Marshal(s) // JSON strings are valid YAML double-quoted scalars
	return string(b)
}

// Login is what Claude Code keeps about the account it is signed in to.
type Login struct {
	SignedIn bool   `json:"signedIn"`
	Email    string `json:"email,omitempty"`
	Org      string `json:"org,omitempty"`
}

// AccountLogin reads an account's Claude Code login from its config directory.
func AccountLogin(dir string) Login {
	home, _ := os.UserHomeDir()
	state := filepath.Join(home, ".claude.json")
	creds := filepath.Join(home, ".claude", ".credentials.json")
	if dir != "" {
		state, creds = filepath.Join(dir, ".claude.json"), filepath.Join(dir, ".credentials.json")
	}
	var l Login
	if _, err := os.Stat(creds); err == nil {
		l.SignedIn = true
	}
	raw, err := os.ReadFile(state)
	if err != nil {
		return l
	}
	var st struct {
		OAuth struct {
			Email string `json:"emailAddress"`
			Org   string `json:"organizationName"`
		} `json:"oauthAccount"`
	}
	if json.Unmarshal(raw, &st) == nil {
		l.Email, l.Org = st.OAuth.Email, st.OAuth.Org
	}
	return l
}

// FoundAccount is a Claude config directory in the home folder that no account uses yet.
type FoundAccount struct {
	Name string `json:"name"`
	Dir  string `json:"dir"`
	Login
}

// DiscoverAccounts lists ~/.claude-* directories with a login that are not in the config.
func (c *Config) DiscoverAccounts() []FoundAccount {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	used := map[string]bool{}
	for _, d := range c.AccountDirs() {
		if d == "" {
			d = filepath.Join(home, ".claude")
		}
		used[strings.ToLower(filepath.Clean(d))] = true
	}
	matches, _ := filepath.Glob(filepath.Join(home, ".claude*"))
	var out []FoundAccount
	for _, m := range matches {
		if fi, err := os.Stat(m); err != nil || !fi.IsDir() || used[strings.ToLower(filepath.Clean(m))] {
			continue
		}
		l := AccountLogin(m)
		if !l.SignedIn {
			continue
		}
		name := strings.TrimLeft(strings.TrimPrefix(filepath.Base(m), ".claude"), "-_.")
		if name == "" {
			name = "main"
		}
		name = strings.ToLower(name)
		if !ValidAccountName(name) {
			continue
		}
		out = append(out, FoundAccount{Name: name, Dir: "~/" + filepath.Base(m), Login: l})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
