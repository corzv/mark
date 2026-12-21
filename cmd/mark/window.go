package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"mark/internal/bridge"
	"mark/internal/config"
	"mark/internal/desktop"
	"mark/internal/health"
	"mark/internal/secret"
	"mark/internal/store"
	"mark/internal/term"
	"mark/internal/ui"
	"mark/internal/voice"
)

// waTracker remembers WhatsApp's connection state for the window.
type waTracker struct {
	mu    sync.Mutex
	state string
	since time.Time
}

func (w *waTracker) set(s string) {
	w.mu.Lock()
	if s != w.state {
		w.state, w.since = s, time.Now()
	}
	w.mu.Unlock()
}

func (w *waTracker) get() (string, time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.state, w.since
}

type windowDeps struct {
	cfg       *config.Config
	store     *store.Store
	bridge    *bridge.Bridge
	desk      *desktop.Desktop
	tr        *voice.Transcriber
	sp        *voice.Speaker
	vault     *secret.Vault
	wa        *waTracker
	mcpURL    string
	started   time.Time
	log       *slog.Logger
	shutdown  func()
	delegates *delegateHost
	terms     *term.Manager
	claude    func(term.Spec) (*term.Session, error)
	hook      func(ctx context.Context, id string, body []byte) ([]byte, error)
	follow    func(id string, on bool)
	session   func(id string) (any, bool)
}

// startWindow serves Mark's window and keeps its health checks fresh.
func startWindow(ctx context.Context, d windowDeps) error {
	cfg := d.cfg
	checker := health.NewChecker(probes(cfg, d.vault), 5*time.Minute)
	go checker.Run(ctx)
	claudeMem := &health.Sampler{PID: func() int { return d.bridge.Snapshot().ClaudePID }}
	go claudeMem.Run(ctx)

	terminal := func(title, command string) func() error {
		return func() error {
			cmd := exec.Command("cmd.exe", "/c", "start", title, "pwsh", "-NoExit", "-Command", command)
			if err := cmd.Start(); err != nil {
				return err
			}
			go func() { _ = cmd.Wait(); time.Sleep(time.Minute); checker.Refresh() }()
			return nil
		}
	}
	open := func(target string) func() error { return func() error { return desktop.Open(target) } }
	actions := map[string]func() error{
		"login-github":      terminal("GitHub", "gh auth login"),
		"login-vercel":      terminal("Vercel", "vercel login"),
		"login-railway":     terminal("Railway", "railway login"),
		"login-supabase":    terminal("Supabase", "supabase login"),
		"sentry-token":      open("https://sentry.io/settings/account/api/auth-tokens/"),
		"gmail-setup":       open("https://console.cloud.google.com/apis/credentials"),
		"claude-connectors": open("https://claude.ai/settings/connectors"),
		"login-sentry":      terminal("Sentry", "sentry-cli login"),
		"whatsapp-qr":       open(filepath.Join(cfg.DataDir, "run", "whatsapp.html")),
		"recheck":           func() error { checker.Refresh(); return nil },
		"open-log":          open(filepath.Join(cfg.DataDir, "mark.log")),
	}

	system := func() any {
		snap := d.bridge.Snapshot()
		state, since := d.wa.get()
		msgs, _ := d.store.MessageCounts(60)
		tools, _ := d.store.ToolCounts(60)
		mcpTools, _ := d.store.MCPToolCounts(60)
		svc := []health.Service{waService(state, since, msgs)}
		claude := health.Service{Key: "claude", Name: "claude code", State: health.OK, Spark: tools}
		switch {
		case snap.Paused:
			claude.State, claude.Detail = health.Bad, "Detenido con /kill; /start para reanudar"
		case snap.Busy:
			claude.Detail = "Trabajando desde hace " + humanize(time.Since(snap.TurnStarted))
		case snap.Live:
			claude.Detail = "En espera con la sesión abierta"
		default:
			claude.Detail = "Se abre con el próximo mensaje"
		}
		svc = append(svc, claude, health.Service{Key: "mcp", Name: "mcp server", State: health.OK, Detail: strings.TrimPrefix(d.mcpURL, "http://"), Spark: mcpTools})
		if d.tr != nil {
			svc = append(svc, health.Service{Key: "whisper", Name: "whisper.cpp", State: health.OK, Detail: "Modelo " + strings.TrimSuffix(filepath.Base(cfg.Voice.WhisperModel), ".bin")})
		} else {
			svc = append(svc, health.Service{Key: "whisper", Name: "whisper.cpp", State: health.Off, Detail: "Sin configurar, corre scripts/setup-voice.ps1"})
		}
		if d.sp != nil {
			svc = append(svc, health.Service{Key: "voice", Name: "voz", State: health.OK, Detail: "edge-tts " + cfg.Voice.TTSVoice})
		} else {
			svc = append(svc, health.Service{Key: "voice", Name: "voz", State: health.Off, Detail: "Sin configurar"})
		}
		bar := health.Service{Key: "bar", Name: "barra", State: health.OK, Detail: "Ctrl+Alt+M: tocar abre la barra, mantener para hablar"}
		switch {
		case d.desk == nil:
			bar.State, bar.Detail = health.Off, "Desactivada en la config"
		case !d.desk.HasBar():
			bar.State, bar.Detail = health.Warn, "WebView2 no disponible, solo mantener para hablar"
		case !d.desk.HotkeyRegistered():
			bar.State, bar.Detail = health.Warn, "Otra app tiene Ctrl+Alt+M, se detecta por sondeo"
		}
		svc = append(svc, bar, health.Service{Key: "git", Name: "git guard", State: health.OK, Detail: "Commits sin co-autor con hooks propios"})
		if cfg.Alerts.NtfyURL != "" {
			svc = append(svc, health.Service{Key: "ntfy", Name: "alertas", State: health.OK, Detail: "ntfy, fuera de WhatsApp"})
		} else {
			svc = append(svc, health.Service{Key: "ntfy", Name: "alertas", State: health.Off, Detail: "Sin ntfy_url en la config"})
		}
		return map[string]any{
			"started":     d.started,
			"pid":         os.Getpid(),
			"whatsapp":    state,
			"services":    svc,
			"connections": append(channels(cfg, snap, state), checker.Connections()...),
			"resources":   map[string]any{"claude": claudeMem.Points(), "mark": health.MemoryMB(os.Getpid())},
		}
	}

	accts := &accountsHost{cfg: cfg, br: d.bridge, terminal: terminal}
	team := &teamHost{cfg: cfg, br: d.bridge, st: d.store, vault: d.vault, delegates: d.delegates, log: d.log}
	srv := &ui.Server{Bridge: d.bridge, Store: d.store, System: system, Actions: actions, Accts: accts, Team: team, Shutdown: d.shutdown, Log: d.log,
		Terms: d.terms, Claude: d.claude, Open: desktop.Open, Hook: d.hook, Follow: d.follow, Session: d.session}
	return srv.Start(ctx, cfg.DataDir)
}

func waService(state string, since time.Time, spark []int) health.Service {
	s := health.Service{Key: "whatsapp", Name: "whatsapp", Spark: spark}
	switch state {
	case "connected":
		s.State, s.Detail = health.OK, "Dispositivo vinculado"
		s.Since = humanize(time.Since(since))
	case "waiting_qr":
		s.State, s.Detail = health.Bad, "Falta escanear el código QR"
		s.Action = &health.Action{ID: "whatsapp-qr", Label: "Ver QR"}
	case "logged_out":
		s.State, s.Detail = health.Bad, "Se cerró la sesión; vuelve a vincular"
		s.Action = &health.Action{ID: "whatsapp-qr", Label: "Ver QR"}
	default:
		s.State, s.Detail = health.Warn, "Conectando"
	}
	return s
}

// channels are the ways Mark reaches the owner and Claude, shown with the connections.
func channels(cfg *config.Config, snap bridge.Snapshot, waState string) []health.Connection {
	wa := health.Connection{Key: "whatsapp", Group: "channel", Name: "WhatsApp", Method: "dispositivo vinculado"}
	switch waState {
	case "connected":
		wa.State, wa.Account, wa.Text = health.OK, "dispositivo vinculado", "conectado"
	case "waiting_qr", "logged_out":
		wa.State, wa.Text = health.Bad, "falta vincular"
		wa.Action = &health.Action{ID: "whatsapp-qr", Label: "Ver QR", Primary: true}
		wa.Steps = []string{"Abre WhatsApp en el teléfono de Mark", "Dispositivos vinculados, Vincular un dispositivo", "Escanea el código QR"}
	default:
		wa.State, wa.Text = health.Warn, "conectando"
	}
	cl := health.Connection{Key: "claude", Group: "channel", Name: "Claude", Method: "Claude Code", State: health.OK, Text: "listo"}
	switch n := len(snap.Accounts); {
	case n == 0:
		cl.State, cl.Text = health.Bad, "sin cuentas en la config"
	case n == 1:
		cl.Account = snap.Account
	default:
		cl.Account = fmt.Sprintf("%d cuentas", n)
	}
	if snap.Paused {
		cl.State, cl.Text = health.Bad, "detenido con /kill"
		cl.Steps = []string{"Manda /start con tu código por WhatsApp para reanudar"}
	}
	nt := health.Connection{Key: "ntfy", Group: "channel", Name: "ntfy", Method: "alertas fuera de WhatsApp"}
	if cfg.Alerts.NtfyURL != "" {
		nt.State, nt.Account, nt.Text = health.OK, "tema privado", "listo"
	} else {
		nt.State, nt.Text = health.Off, "sin configurar"
		nt.Steps = []string{"Pon alerts.ntfy_url en la config con un tema largo y privado"}
	}
	return []health.Connection{wa, cl, nt}
}

func probes(cfg *config.Config, vault *secret.Vault) []health.Probe {
	gmailAlias := "main"
	for alias := range cfg.Gmail.Accounts {
		if _, err := vault.Get("gmail-" + alias); err != nil {
			gmailAlias = alias
			break
		}
	}
	login := func() []string { return []string{"Inicia sesión una vez en tu terminal"} }
	ps := []health.Probe{
		{Key: "github", Group: "dev", Name: "GitHub", Icon: "branch", Method: "gh cli", Check: health.GitHub,
			Action: &health.Action{ID: "login-github", Label: "Abrir terminal"}, Steps: login(), Command: "gh auth login"},
		{Key: "vercel", Group: "dev", Name: "Vercel", Icon: "out", Method: "cli", Check: health.CLIWhoami("vercel", "whoami"),
			Action: &health.Action{ID: "login-vercel", Label: "Abrir terminal"}, Steps: login(), Command: "vercel login"},
		{Key: "railway", Group: "dev", Name: "Railway", Icon: "term", Method: "cli", Check: health.CLIWhoami("railway", "whoami"),
			Action: &health.Action{ID: "login-railway", Label: "Abrir terminal"}, Steps: login(), Command: "railway login"},
		{Key: "supabase", Group: "dev", Name: "Supabase", Icon: "cpu", Method: "cli", Check: health.Supabase,
			Action: &health.Action{ID: "login-supabase", Label: "Abrir terminal"}, Steps: login(), Command: "supabase login"},
		{Key: "sentry", Group: "dev", Name: "Sentry", Icon: "bell", Method: "sentry-cli", Check: func(ctx context.Context) (string, string, string) {
			if _, err := health.Output(ctx, "sentry-cli", "info", "--quiet"); err == nil {
				return health.OK, "", "conectado"
			}
			return health.Bad, "", "falta token"
		}, Action: &health.Action{ID: "login-sentry", Label: "Abrir terminal"},
			Steps: []string{"Crea un token de autenticación en Sentry", "Pégalo cuando lo pida sentry-cli"}, Command: "sentry-cli login"},
		{Key: "gmail", Group: "work", Name: "Gmail", Icon: "wa", Method: "OAuth con PKCE", Check: func(context.Context) (string, string, string) {
			if cfg.Gmail.Credentials == "" {
				return health.Bad, "", "falta el cliente OAuth"
			}
			var missing []string
			for alias := range cfg.Gmail.Accounts {
				if _, err := vault.Get("gmail-" + alias); err != nil {
					missing = append(missing, alias)
				}
			}
			if len(missing) > 0 {
				return health.Bad, "", "falta autorizar " + missing[0]
			}
			return health.OK, fmt.Sprintf("%d cuentas", len(cfg.Gmail.Accounts)), "conectado"
		}, Action: &health.Action{ID: "gmail-setup", Label: "Abrir Google Cloud", Primary: true},
			Steps:   []string{"Crea un cliente OAuth de escritorio en Google Cloud", "Pon su JSON en gmail.credentials de la config", "Autoriza la cuenta en tu terminal"},
			Command: "mark gmail-auth " + gmailAlias},
	}
	for _, c := range []struct{ key, name string }{{"googlecalendar", "Calendar"}, {"googledrive", "Drive"}, {"linear", "Linear"}, {"slack", "Slack"}} {
		ps = append(ps, health.Probe{Key: c.key, Group: "work", Name: c.name, Icon: "link", Method: "conector de claude.ai",
			Check: func(context.Context) (string, string, string) {
				return health.Warn, "vía claude.ai", "sin verificar"
			}, Action: &health.Action{ID: "claude-connectors", Label: "Abrir claude.ai"},
			Steps: []string{"Se autoriza en claude.ai, Configuración, Conectores", "Mark no puede comprobarlo desde aquí"}})
	}
	for _, c := range cfg.ConnectionList() {
		method := "MCP " + c.Type
		if method == "MCP " {
			method = "MCP"
		}
		ps = append(ps, health.Probe{Key: strings.ToLower(c.Name), Group: "work", Name: c.Name, Icon: "link", Method: method, Check: func(context.Context) (string, string, string) {
			return health.OK, strings.Join(c.Accounts, ", "), "configurada"
		}})
	}
	return ps
}

func humanize(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d s", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	default:
		return fmt.Sprintf("%d h %02d min", int(d.Hours()), int(d.Minutes())%60)
	}
}
