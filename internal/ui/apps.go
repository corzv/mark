package ui

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// What opens what: the editors and browsers this PC has, and the owner's
// choices (a kind of file with an app, links with a browser).

// App is a program Mark can open files or links with.
type App struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Kind  string `json:"kind"` // editor | browser | custom
	Exe   string `json:"-"`
	style string // how it takes a line: goto, jetbrains, colon, npp, "" (it doesn't)
}

// editorDef says where an editor installs; paths are globs under its base.
type editorDef struct {
	id, label, exe, style string
	globs                 []string
}

var editorDefs = []editorDef{
	{"vscode", "VS Code", "Code.exe", "goto", []string{`${LOCALAPPDATA}\Programs\Microsoft VS Code\Code.exe`, `${ProgramFiles}\Microsoft VS Code\Code.exe`}},
	{"vscode-insiders", "VS Code Insiders", "Code - Insiders.exe", "goto", []string{`${LOCALAPPDATA}\Programs\Microsoft VS Code Insiders\Code - Insiders.exe`, `${ProgramFiles}\Microsoft VS Code Insiders\Code - Insiders.exe`}},
	{"cursor", "Cursor", "Cursor.exe", "goto", []string{`${LOCALAPPDATA}\Programs\cursor\Cursor.exe`, `${ProgramFiles}\cursor\Cursor.exe`}},
	{"windsurf", "Windsurf", "Windsurf.exe", "goto", []string{`${LOCALAPPDATA}\Programs\Windsurf\Windsurf.exe`, `${ProgramFiles}\Windsurf\Windsurf.exe`}},
	{"vscodium", "VSCodium", "VSCodium.exe", "goto", []string{`${LOCALAPPDATA}\Programs\VSCodium\VSCodium.exe`, `${ProgramFiles}\VSCodium\VSCodium.exe`}},
	{"kiro", "Kiro", "Kiro.exe", "goto", []string{`${LOCALAPPDATA}\Programs\Kiro\Kiro.exe`}},
	{"antigravity", "Antigravity", "Antigravity.exe", "goto", []string{`${LOCALAPPDATA}\Programs\Antigravity\Antigravity.exe`}},
	{"trae", "Trae", "Trae.exe", "goto", []string{`${LOCALAPPDATA}\Programs\Trae\Trae.exe`}},
	{"zed", "Zed", "Zed.exe", "colon", []string{`${LOCALAPPDATA}\Programs\Zed\Zed.exe`, `${ProgramFiles}\Zed\Zed.exe`}},
	{"sublime", "Sublime Text", "sublime_text.exe", "colon", []string{`${ProgramFiles}\Sublime Text*\sublime_text.exe`}},
	{"notepadpp", "Notepad++", "notepad++.exe", "npp", []string{`${ProgramFiles}\Notepad++\notepad++.exe`, `${ProgramFiles(x86)}\Notepad++\notepad++.exe`}},
	{"intellij", "IntelliJ IDEA", "idea64.exe", "jetbrains", jetbrains("idea64.exe")},
	{"webstorm", "WebStorm", "webstorm64.exe", "jetbrains", jetbrains("webstorm64.exe")},
	{"pycharm", "PyCharm", "pycharm64.exe", "jetbrains", jetbrains("pycharm64.exe")},
	{"goland", "GoLand", "goland64.exe", "jetbrains", jetbrains("goland64.exe")},
	{"phpstorm", "PhpStorm", "phpstorm64.exe", "jetbrains", jetbrains("phpstorm64.exe")},
	{"rider", "Rider", "rider64.exe", "jetbrains", jetbrains("rider64.exe")},
	{"rustrover", "RustRover", "rustrover64.exe", "jetbrains", jetbrains("rustrover64.exe")},
	{"clion", "CLion", "clion64.exe", "jetbrains", jetbrains("clion64.exe")},
	{"android-studio", "Android Studio", "studio64.exe", "jetbrains", []string{`${ProgramFiles}\Android\Android Studio\bin\studio64.exe`}},
	{"notepad", "Notepad", "notepad.exe", "", []string{`${SystemRoot}\System32\notepad.exe`}},
}

func jetbrains(exe string) []string {
	return []string{`${LOCALAPPDATA}\Programs\*\bin\` + exe, `${ProgramFiles}\JetBrains\*\bin\` + exe}
}

var (
	appsMu   sync.Mutex
	appsAt   time.Time
	appsSeen []App
)

// Apps lists the editors and browsers on this PC (looked up again every few
// minutes: one may have been installed).
func Apps() []App {
	appsMu.Lock()
	defer appsMu.Unlock()
	if appsSeen != nil && time.Since(appsAt) < 5*time.Minute {
		return appsSeen
	}
	out := []App{}
	for _, d := range editorDefs {
		if exe := findEditor(d); exe != "" {
			out = append(out, App{ID: d.id, Label: d.label, Kind: "editor", Exe: exe, style: d.style})
		}
	}
	appsSeen, appsAt = append(out, browsers()...), time.Now()
	return appsSeen
}

func findEditor(d editorDef) string {
	for _, g := range d.globs {
		g = os.Expand(g, os.Getenv)
		if !filepath.IsAbs(g) { // its variable is not set
			continue
		}
		if hits, _ := filepath.Glob(g); len(hits) > 0 {
			sort.Strings(hits)
			return hits[len(hits)-1] // the newest version by name
		}
	}
	return appPath(d.exe)
}

// Prefs are the owner's choices in the window (window.json in Mark's folder).
type Prefs struct {
	// Openers says what opens each extension ("png"): mark (the editor),
	// preview, system (the default app) or an app's id.
	Openers map[string]string `json:"openers"`
	// Editor opens text files that have no opener of their own.
	Editor string `json:"editor"`
	// Browser opens links: system or an app's id.
	Browser string `json:"browser"`
	// Custom are programs added by hand.
	Custom []CustomApp `json:"custom"`
	// Term are the terminal's options, which only the page reads.
	Term json.RawMessage `json:"term,omitempty"`
}

// CustomApp is a program the owner added.
type CustomApp struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Exe   string `json:"exe"`
}

func prefsPath(dataDir string) string { return filepath.Join(dataDir, "window.json") }

// ReadPrefs reads the owner's choices; what is missing takes its default.
func ReadPrefs(dataDir string) Prefs {
	var p Prefs
	if b, err := os.ReadFile(prefsPath(dataDir)); err == nil {
		if json.Unmarshal(b, &p) != nil {
			p = Prefs{}
		}
	}
	if p.Openers == nil {
		p.Openers = map[string]string{}
	}
	if p.Editor == "" {
		p.Editor = "mark"
	}
	if p.Browser == "" {
		p.Browser = "system"
	}
	if p.Custom == nil {
		p.Custom = []CustomApp{}
	}
	return p
}

func (p Prefs) check() error {
	if len(p.Openers) > 500 || len(p.Custom) > 50 {
		return errors.New("too many")
	}
	seen := map[string]bool{}
	for _, c := range p.Custom {
		if !strings.HasPrefix(c.ID, "custom:") || strings.TrimSpace(c.Label) == "" || seen[c.ID] {
			return errors.New("an app needs a name")
		}
		seen[c.ID] = true
		if st, err := os.Stat(c.Exe); err != nil || st.IsDir() || !filepath.IsAbs(c.Exe) || !strings.EqualFold(filepath.Ext(c.Exe), ".exe") {
			return errors.New("not a program (.exe): " + c.Exe)
		}
	}
	return nil
}

func writePrefs(dataDir string, p Prefs) error {
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	tmp := prefsPath(dataDir) + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, prefsPath(dataDir))
}

func (s *Server) prefs(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, ReadPrefs(s.dataDir), nil)
}

func (s *Server) savePrefs(w http.ResponseWriter, r *http.Request) {
	var p Prefs
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&p); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := p.check(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.prefsMu.Lock()
	defer s.prefsMu.Unlock()
	if err := writePrefs(s.dataDir, p); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, ReadPrefs(s.dataDir), nil)
}

func (s *Server) apps(w http.ResponseWriter, _ *http.Request) {
	list := append([]App{}, Apps()...)
	for _, c := range ReadPrefs(s.dataDir).Custom {
		list = append(list, App{ID: c.ID, Label: c.Label, Kind: "custom"})
	}
	writeJSON(w, list, nil)
}

// Target is something to open: a web address or a file, with an app ("" or
// system: the default one; choose: Windows asks which), at a line.
type Target struct {
	Target string `json:"target"`
	With   string `json:"with"`
	Line   int    `json:"line"`
	Col    int    `json:"col"`
}

func isWeb(target string) bool {
	u, err := url.Parse(target)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// command is what opens t, or nil when the system's default app does. A program
// or a script never goes to the default app, which would run it.
func (t *Target) command(dataDir string) ([]string, error) {
	web := isWeb(t.Target)
	system := t.With == "" || t.With == "system"
	if !web {
		check := existingFile
		if system {
			check = OpenableFile
		}
		p, err := check(t.Target)
		if err != nil {
			return nil, err
		}
		t.Target = p
	}
	if system {
		return nil, nil
	}
	if t.With == "choose" {
		if web {
			return nil, errors.New("only a file can be opened with another app")
		}
		return chooseApp(t.Target), nil
	}
	for _, a := range Apps() {
		if a.ID == t.With {
			if web && a.Kind != "browser" {
				return nil, errors.New(a.Label + " does not open links")
			}
			return append([]string{a.Exe}, a.args(t.Target, t.Line, t.Col)...), nil
		}
	}
	for _, c := range ReadPrefs(dataDir).Custom {
		if c.ID == t.With {
			return []string{c.Exe, t.Target}, nil
		}
	}
	return nil, errors.New("that app is not on this PC any more")
}

func (a App) args(target string, line, col int) []string {
	if line <= 0 {
		return []string{target}
	}
	col = max(col, 1)
	l, c := strconv.Itoa(line), strconv.Itoa(col)
	switch a.style {
	case "goto":
		return []string{"--goto", target + ":" + l + ":" + c}
	case "colon":
		return []string{target + ":" + l + ":" + c}
	case "jetbrains":
		return []string{"--line", l, "--column", c, target}
	case "npp":
		return []string{"-n" + l, "-c" + c, target}
	}
	return []string{target}
}

func existingFile(target string) (string, error) {
	p, err := cleanPath(target)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(p); err != nil {
		return "", errors.New("no such file")
	}
	return p, nil
}

// OpenTarget opens t. Mark's window calls it itself, so what opens comes to the
// front (Windows keeps apps started from the background behind).
func OpenTarget(dataDir string, t Target) error {
	argv, err := t.command(dataDir)
	if err != nil {
		return err
	}
	if argv == nil {
		return openLocal(t.Target)
	}
	return startApp(argv)
}

func startApp(argv []string) error {
	cmd := exec.Command(argv[0], argv[1:]...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
