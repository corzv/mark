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
	cfg     *config.Config
	store   *store.Store
	bridge  *bridge.Bridge
	desk    *desktop.Desktop
	tr      *voice.Transcriber
	sp      *voice.Speaker
	vault   *secret.Vault
	wa      *waTracker
	mcpURL  string
	started time.Time
	log     *slog.Logger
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
		"whatsapp-qr":       open(filepath.Join(cfg.DataDir, "run", "whatsapp.html")),
		"recheck":           func() error { checker.Refresh(); return nil },
	}

	system := func() any {
		snap := d.bridge.Snapshot()
		state, since := d.wa.get()
		msgs, _ := d.store.MessageCounts(30)
		tools, _ := d.store.ToolCounts(30)
		svc := []health.Service{waService(state, since, msgs)}
		claude := health.Service{Name: "claude code", State: health.OK, Spark: tools}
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
		svc = append(svc, claude, health.Service{Name: "mcp server", State: health.OK, Detail: strings.TrimPrefix(d.mcpURL, "http://")})
		if d.tr != nil {
			svc = append(svc, health.Service{Name: "whisper.cpp", State: health.OK, Detail: "Modelo " + strings.TrimSuffix(filepath.Base(cfg.Voice.WhisperModel), ".bin")})
		} else {
			svc = append(svc, health.Service{Name: "whisper.cpp", State: health.Off, Detail: "Sin configurar, corre scripts/setup-voice.ps1"})
		}
		if d.sp != nil {
			svc = append(svc, health.Service{Name: "voz", State: health.OK, Detail: "edge-tts " + cfg.Voice.TTSVoice})
		} else {
			svc = append(svc, health.Service{Name: "voz", State: health.Off, Detail: "Sin configurar"})
		}
		bar := health.Service{Name: "barra", State: health.OK, Detail: "Ctrl+Alt+M: tocar abre la barra, mantener para hablar"}
		switch {
		case d.desk == nil:
			bar.State, bar.Detail = health.Off, "Desactivada en la config"
		case !d.desk.HasBar():
			bar.State, bar.Detail = health.Warn, "WebView2 no disponible, solo mantener para hablar"
		case !d.desk.HotkeyRegistered():
			bar.State, bar.Detail = health.Warn, "Otra app tiene Ctrl+Alt+M, se detecta por sondeo"
		}
		svc = append(svc, bar, health.Service{Name: "git guard", State: health.OK, Detail: "Commits sin co-autor con hooks propios"})
		if cfg.Alerts.NtfyURL != "" {
			svc = append(svc, health.Service{Name: "alertas", State: health.OK, Detail: "ntfy, fuera de WhatsApp"})
		} else {
			svc = append(svc, health.Service{Name: "alertas", State: health.Off, Detail: "Sin ntfy_url en la config"})
		}
		return map[string]any{
			"started":     d.started,
			"pid":         os.Getpid(),
			"whatsapp":    state,
			"services":    svc,
			"connections": checker.Connections(),
			"resources":   map[string]any{"claude": claudeMem.Points(), "mark": health.MemoryMB(os.Getpid())},
		}
	}

	srv := &ui.Server{Bridge: d.bridge, Store: d.store, System: system, Actions: actions, Log: d.log}
	return srv.Start(ctx, cfg.DataDir)
}

func waService(state string, since time.Time, spark []int) health.Service {
	s := health.Service{Name: "whatsapp", Spark: spark}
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

func probes(cfg *config.Config, vault *secret.Vault) []health.Probe {
	ps := []health.Probe{
		{Name: "GitHub", Icon: "branch", Method: "gh cli", Check: health.GitHub, Action: &health.Action{ID: "login-github", Label: "gh auth login"}},
		{Name: "Vercel", Icon: "out", Method: "cli", Check: health.CLIWhoami("vercel", "whoami"), Action: &health.Action{ID: "login-vercel", Label: "vercel login"}},
		{Name: "Railway", Icon: "term", Method: "cli", Check: health.CLIWhoami("railway", "whoami"), Action: &health.Action{ID: "login-railway", Label: "railway login"}},
		{Name: "Supabase", Icon: "cpu", Method: "cli", Check: health.Supabase, Action: &health.Action{ID: "login-supabase", Label: "supabase login"}},
		{Name: "Sentry", Icon: "bell", Method: "sentry-cli", Check: func(ctx context.Context) (string, string, string) {
			if _, err := health.Output(ctx, "sentry-cli", "info", "--quiet"); err == nil {
				return health.OK, "", "conectado"
			}
			return health.Bad, "", "falta token"
		}, Action: &health.Action{ID: "sentry-token", Label: "Crear token"}},
		{Name: "Gmail", Icon: "wa", Method: "OAuth con PKCE", Check: func(context.Context) (string, string, string) {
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
				return health.Bad, "", "corre mark gmail-auth " + missing[0]
			}
			return health.OK, fmt.Sprintf("%d cuentas", len(cfg.Gmail.Accounts)), "conectado"
		}, Action: &health.Action{ID: "gmail-setup", Label: "Configurar", Primary: true}},
		{Name: "Conectores claude.ai", Icon: "link", Method: "Calendar, Drive, Linear, Slack", Check: func(context.Context) (string, string, string) {
			return health.Warn, "", "se autorizan en claude.ai"
		}, Action: &health.Action{ID: "claude-connectors", Label: "Abrir claude.ai"}},
	}
	for _, c := range cfg.Connections {
		method := "MCP " + c.Type
		if method == "MCP " {
			method = "MCP"
		}
		ps = append(ps, health.Probe{Name: c.Name, Icon: "link", Method: method, Check: func(context.Context) (string, string, string) {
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
