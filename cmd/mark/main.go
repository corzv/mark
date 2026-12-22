// Command mark runs Mark: a WhatsApp ↔ Claude Code personal assistant.
//
//	mark [-config path] [-debug]          run the assistant
//	mark totp-setup                       enroll the authenticator app
//	mark secret set|get-names|delete NAME manage encrypted secrets
//	mark gmail-auth ALIAS                 connect a Gmail account
//	mark console                          Mark's window: banner, status and live activity
//	mark restart                          restart Mark; its terminals go on
//	mark update                           build Mark from its source, install it and restart
//	mark check                            whether Mark could start with its config
//	mark terminals, mark watch            processes Mark starts for itself (internal)
//	mark hook pre-tool-use                Claude Code hook: keeps Claude off credentials (internal)
package main

// The icon in rsrc_windows_amd64.syso comes from assets/mark.ico; regenerate it with go generate.
//go:generate go run github.com/tc-hib/go-winres@v0.3.3 simply --arch amd64 --manifest none --icon ../../assets/mark.ico --product-name Mark --file-description Mark

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"mark/internal/alert"
	"mark/internal/bridge"
	"mark/internal/catalog"
	"mark/internal/claude"
	"mark/internal/config"
	"mark/internal/connections"
	"mark/internal/console"
	"mark/internal/desktop"
	"mark/internal/gitguard"
	"mark/internal/gmail"
	"mark/internal/grants"
	"mark/internal/guard"
	"mark/internal/mcpserver"
	"mark/internal/media"
	"mark/internal/policy"
	"mark/internal/projects"
	"mark/internal/qrpage"
	"mark/internal/secret"
	"mark/internal/selfupdate"
	"mark/internal/store"
	"mark/internal/term"
	"mark/internal/termlink"
	"mark/internal/totp"
	"mark/internal/voice"
	"mark/internal/wa"
	"mark/prompts"
)

func main() {
	args := os.Args[1:]
	sub := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("mark", flag.ExitOnError)
	configPath := fs.String("config", "", "path to config.yaml (default ~/.mark/config.yaml)")
	debug := fs.Bool("debug", false, "verbose logging")
	terminal := fs.Bool("terminal", false, "console: show the terminal view instead of the window")
	_ = fs.Parse(args)

	if sub == "asker" { // asks consoles who reads the keyboard; its output is the answers
		term.ServeAsker(os.Stdin, os.Stdout)
		return
	}
	level := slog.LevelInfo
	if *debug {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level}))

	var err error
	// Double-clicking mark.exe opens the window, which starts Mark in the
	// background, instead of running the assistant in a bare terminal.
	if sub == "" && launchedByDoubleClick() {
		sub = "console"
	}
	switch sub {
	case "":
		err = run(*configPath, log)
	case "totp-setup":
		err = totpSetup(*configPath)
	case "secret":
		err = secretCmd(*configPath, fs.Args())
	case "gmail-auth":
		err = gmailAuth(*configPath, fs.Args())
	case "console":
		err = runConsole(*configPath, *terminal)
	case "terminals":
		err = runTerminals(*configPath)
	case "watch":
		err = runWatch(*configPath)
	case "check":
		err = runCheck(*configPath)
	case "restart", "update":
		err = runSelf(*configPath, sub)
	case "hook":
		runHook(*configPath, fs.Args())
		return
	default:
		err = fmt.Errorf("unknown command %q (commands: console, restart, update, check, totp-setup, secret, gmail-auth, hook)", sub)
	}
	if err != nil {
		log.Error("mark stopped", "err", err)
		os.Exit(1)
	}
}

func loadConfig(path string) (*config.Config, error) {
	if path == "" {
		p, err := config.DefaultPath()
		if err != nil {
			return nil, err
		}
		path = p
	}
	cfg, err := config.Load(path)
	if err != nil {
		return nil, err
	}
	return cfg, os.MkdirAll(cfg.DataDir, 0o700)
}

func totpKeyPath(cfg *config.Config) string     { return filepath.Join(cfg.DataDir, "totp.key") }
func totpPendingPath(cfg *config.Config) string { return filepath.Join(cfg.DataDir, "totp.pending") }

func run(configPath string, log *slog.Logger) error {
	if err := singleInstance(); err != nil {
		return err
	}
	cfg, err := loadConfig(configPath)
	if err != nil {
		return err
	}
	st, err := store.Open(filepath.Join(cfg.DataDir, "mark.db"))
	if err != nil {
		return err
	}
	defer st.Close()

	runner, err := claude.NewRunner(cfg.Claude.Path, log)
	if err != nil {
		return err
	}
	pol, err := policy.New(cfg.Permissions.Rules, cfg.Permissions.Default)
	if err != nil {
		return err
	}
	verifier, err := totp.Load(totpKeyPath(cfg))
	if err != nil {
		return fmt.Errorf("load totp key: %w", err)
	}
	if verifier == nil {
		log.Warn("no authenticator active: critical actions are blocked; run `mark totp-setup`, then send /totp CODE")
	}

	hooksDir := filepath.Join(cfg.DataDir, "git-hooks")
	if err := gitguard.InstallHooks(hooksDir); err != nil {
		return fmt.Errorf("install git hooks: %w", err)
	}
	// Long approvals must not hit Claude Code's MCP tool timeout.
	toolTimeoutMS := (cfg.Permissions.Timeout.Milliseconds()) + 60_000
	extraEnv := append(gitguard.Env(os.Environ(), hooksDir), fmt.Sprintf("MCP_TOOL_TIMEOUT=%d", toolTimeoutMS))

	style := prompts.Style
	if cfg.Claude.StylePromptFile != "" {
		raw, err := os.ReadFile(cfg.Claude.StylePromptFile)
		if err != nil {
			return fmt.Errorf("read style prompt: %w", err)
		}
		style = string(raw)
	}

	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithCancel(sigCtx)
	defer cancel()
	var closing atomic.Bool // on purpose: the terminals end too
	// The window closing stops Mark for good: the flag keeps the supervisor from restarting it.
	shutdown := func() { closing.Store(true); _ = os.WriteFile(console.StopFlag(), nil, 0o600); cancel() }

	mcpSrv, err := mcpserver.Listen(log)
	if err != nil {
		return err
	}
	defer mcpSrv.Close()

	vault, err := secret.OpenVault(filepath.Join(cfg.DataDir, "secrets"))
	if err != nil {
		return err
	}
	var mail mcpserver.Mail
	if cfg.Gmail.Credentials != "" {
		gm, err := gmail.New(cfg.Gmail.Credentials, cfg.Gmail.Accounts, vault)
		if err != nil {
			return err
		}
		mail = gm
	}
	runDir := filepath.Join(cfg.DataDir, "run")
	mcpConfigFor := func(account string) (string, []string, error) {
		servers, warnings := connections.Build(map[string]any{mcpserver.ServerName: mcpSrv.Entry()}, liveConnections(cfg, st), account, vault)
		path, err := connections.WriteFile(runDir, account, servers)
		return path, warnings, err
	}

	inbox := filepath.Join(cfg.DataDir, "inbox")
	grd, err := newGuard(cfg, inbox)
	if err != nil {
		return err
	}
	exe, err := guard.Exe()
	if err != nil {
		return fmt.Errorf("locate mark.exe for the guard hook: %w", err)
	}
	hookArgs := []string{"hook"}
	if configPath != "" {
		hookArgs = append(hookArgs, "-config", configPath)
	}
	hookSettings := guard.HookSettings(exe, append(hookArgs, "pre-tool-use")...)

	cat := catalog.New(log)
	delegates := &delegateHost{srv: mcpSrv, cfg: cfg, vault: vault, cat: cat, runDir: runDir}
	go delegates.refreshGrantedConnections(ctx, st, log)
	owners := &ownerCache{}
	go owners.get() // asks gh and vercel who the owner is, in the background
	client, err := wa.Open(ctx, filepath.Join(cfg.DataDir, "whatsapp.db"), inbox, cfg.OwnerPhone, cfg.Chat.MaxMessageAge, log)
	if err != nil {
		return err
	}
	defer client.Close()
	status := console.Status{PID: os.Getpid(), StartedAt: time.Now(), WhatsApp: "connecting"}
	_ = console.WriteStatus(cfg.DataDir, status)
	waState := &waTracker{state: "connecting", since: time.Now()}
	client.OnState = func(s string) {
		waState.set(s)
		status.WhatsApp = s
		if err := console.WriteStatus(cfg.DataDir, status); err != nil {
			log.Warn("write status", "err", err)
		}
	}
	client.QRPage = qrpage.New(filepath.Join(cfg.DataDir, "run"), "whatsapp", "Link WhatsApp to Mark")
	client.OpenPage = desktop.Open

	deps := bridge.Deps{
		Config: cfg, Store: st, Messenger: client, Runner: runner, Log: log, Style: style,
		Policy: pol, TOTP: verifier, Alerts: alert.New(cfg.Alerts.NtfyURL, log),
		MCPConfigFor: mcpConfigFor, ExtraEnv: extraEnv, Inbox: inbox, Vault: vault,
		TOTPPendingPath: totpPendingPath(cfg), TOTPKeyPath: totpKeyPath(cfg),
		Delegates: delegates, Catalog: cat, Guard: grd, HookSettings: hookSettings,
		PersonHook: func(id int64) string {
			return guard.HookSettings(exe, append(hookArgs, "pre-tool-use", "person", strconv.FormatInt(id, 10))...)
		},
		GrantsEnv: func() grants.Env { return grants.DefaultEnv(owners.get()) },
	}
	projectIndex := projects.NewCache(filepath.Join(cfg.DataDir, "projects.json"), func() []string {
		folders := cfg.FolderOptions()
		for _, d := range cfg.Projects {
			if d = filepath.Clean(d); !slices.Contains(folders, d) {
				folders = append(folders, d)
			}
		}
		return folders
	}, projects.Exec, log)
	projectIndex.Start(ctx)
	deps.Projects = projectIndex
	me, err := itself(cfg)
	if err != nil {
		return err
	}
	deps.Self = &selfHost{Mark: me, cfg: cfg, stop: cancel}
	v := cfg.Voice
	tr, err := voice.NewTranscriber(v.WhisperCLI, v.WhisperModel, v.Language, v.FFmpeg)
	if err != nil {
		return err
	}
	if tr != nil { // keep the interface nil when not configured
		tr.OnDemand(ctx, log, v.WhisperIdle())
		deps.Transcriber = tr
	} else {
		log.Warn("voice notes disabled: set voice.whisper_cli and voice.whisper_model (scripts/setup-voice.ps1)")
	}
	sp, err := voice.NewSpeaker(v.Python, v.TTSVoice, v.FFmpeg)
	if err != nil {
		return err
	}
	if sp != nil {
		deps.Speaker = sp
	}
	deps.Show = desktop.Open
	deps.Sticker = func(ctx context.Context, path string) (string, bool, error) {
		return media.StickerToPNG(ctx, v.Python, path)
	}
	var desk *desktop.Desktop
	if cfg.Desktop.Enabled {
		desk = &desktop.Desktop{Hotkey: cfg.Desktop.Hotkey, Mic: cfg.Desktop.Mic, FFmpeg: v.FFmpeg,
			Transcriber: tr, Speaker: sp, Log: log, DataDir: filepath.Join(cfg.DataDir, "webview")}
		if err := desk.Start(ctx); err != nil {
			return fmt.Errorf("desktop voice: %w", err)
		}
		deps.Speech = desk
		if desk.HasBar() {
			deps.Desk = desk
		}
	}
	br := bridge.New(ctx, deps)
	client.OnPicture = br.PictureChanged
	if desk != nil {
		desk.SetHandlers(desktop.Handlers{
			Speech: br.HandleDesktop,
			Text:   br.HandleBar,
			Stop: func() {
				if br.StopTask() {
					desk.Post("note", "⏹️ Cancelled. The session stays.", nil)
				} else {
					desk.Post("note", "There is nothing running.", nil)
				}
			},
		})
	}
	defer br.Close()
	mcpSrv.Serve(br, mail)
	terms := term.NewManager(cfg.DataDir, cfg.Terminal.Shell, log)
	terms.Blocks = !cfg.Terminal.OwnPrompt
	terms.StartDir = cfg.TerminalStart()
	// The claude you type in Mark's shells gets Mark's terminal hook (a file, as
	// a shell argument would mangle JSON), so WhatsApp can follow that session.
	if p := filepath.Join(cfg.DataDir, "terminals", "claude-settings.json"); os.MkdirAll(filepath.Dir(p), 0o700) == nil &&
		os.WriteFile(p, []byte(shellClaudeSettings(exe, hookArgs, cfg.Permissions.Timeout)), 0o600) == nil {
		terms.Env = append(terms.Env, "MARK_CLAUDE_SETTINGS="+p)
	}
	terms.Host = hostTerminals(cfg)
	terms.Asker = func() *exec.Cmd { return exec.Command(exe, "asker") }
	// Closing Mark ends its terminals. Restarting it, or a failure, leaves them
	// in their host for the next one.
	defer func() {
		if closing.Load() || sigCtx.Err() != nil {
			terms.CloseAll()
		} else {
			terms.Detach()
		}
	}()
	kept := terms.Reattach()
	claudeTerms := &claudeTerminals{cfg: cfg, terms: terms, runner: runner, br: br, log: log,
		settings: terminalHookSettings(exe, hookArgs, cfg.Permissions.Timeout), gitEnv: gitguard.Env(os.Environ(), hooksDir)}
	link := &termlink.Link{Terms: terms, Say: br.Say, Approve: br.ApproveTerminal, ProgressEvery: cfg.Chat.ProgressInterval, Log: log,
		ConfigDir: func(account string) string { a, _ := cfg.Account(account); return a.ConfigDir }}
	br.SetTerminals(link)
	for _, t := range kept {
		if t.Remote != "" { // WhatsApp was following it
			if _, err := link.Attach(t.ID); err != nil {
				log.Warn("terminal not followed again", "id", t.ID, "err", err)
			}
		}
	}
	if err := startWindow(ctx, windowDeps{cfg: cfg, store: st, bridge: br, desk: desk, tr: tr, sp: sp, vault: vault,
		wa: waState, mcpURL: mcpSrv.URL(), started: time.Now(), log: log, shutdown: shutdown, delegates: delegates,
		terms: terms, build: selfupdate.Version(exe), claude: claudeTerms.open, hook: link.HandleHook, follow: func(id string, on bool) {
			if !on {
				id = ""
			}
			br.FollowTerminal(id)
		}, session: func(id string) (any, bool) { return link.Session(id) }}); err != nil {
		log.Warn("window server not started", "err", err)
	}

	client.OnStale = br.HandleStale
	if err := client.Start(ctx, br.HandleIncoming, br.Announce); err != nil {
		return err
	}
	go func() {
		st, ok := me.TakeResume(ctx)
		if !ok {
			return
		}
		for end := time.Now().Add(time.Minute); time.Now().Before(end); time.Sleep(time.Second) {
			if s, _ := waState.get(); s == "connected" || ctx.Err() != nil {
				break
			}
		}
		br.Resumed(st)
	}()
	log.Info("mark is running", "owner", cfg.OwnerPhone, "data_dir", cfg.DataDir)

	<-ctx.Done()
	log.Info("shutting down")
	return nil
}

// ownerCache remembers who the owner is on GitHub and Vercel; it asks again every
// few minutes while one is unknown (a CLI not logged in yet).
type ownerCache struct {
	mu      sync.Mutex
	o       grants.Owner
	checked time.Time
}

func (c *ownerCache) get() grants.Owner {
	c.mu.Lock()
	defer c.mu.Unlock()
	stale := time.Since(c.checked) > time.Hour || ((c.o.GitHub == "" || c.o.Vercel == "") && time.Since(c.checked) > 5*time.Minute)
	if stale {
		fresh := grants.DetectOwner()
		if fresh.GitHub == "" {
			fresh.GitHub = c.o.GitHub
		}
		if fresh.Vercel == "" {
			fresh.Vercel = c.o.Vercel
		}
		c.o, c.checked = fresh, time.Now()
	}
	return c.o
}

func totpSetup(configPath string) error {
	cfg, err := loadConfig(configPath)
	if err != nil {
		return err
	}
	if _, err := os.Stat(totpKeyPath(cfg)); err == nil {
		return errors.New("an authenticator is already active; delete " + totpKeyPath(cfg) + " first to replace it")
	}
	key, err := totp.Generate(cfg.OwnerName)
	if err != nil {
		return err
	}
	if err := totp.Save(totpPendingPath(cfg), key); err != nil {
		return err
	}
	page := qrpage.New(filepath.Join(cfg.DataDir, "run"), "totp", "Mark authenticator app")
	if err := page.Show(key.URL(), "Scan it with your authenticator app (Google Authenticator, Authy, 1Password…). "+
		"Then send Mark on WhatsApp: /totp and the 6-digit code. Manual key: "+key.Secret()); err != nil {
		return err
	}
	_ = desktop.Open(page.HTMLPath())
	// The secret is only shown on the local page, never on stdout (logs, transcripts).
	fmt.Println("Opened the authenticator QR in your browser:", page.HTMLPath())
	fmt.Println("Scan it, then send Mark on WhatsApp: /totp <6-digit code>. It activates without restarting.")
	return nil
}

func secretCmd(configPath string, args []string) error {
	cfg, err := loadConfig(configPath)
	if err != nil {
		return err
	}
	vault, err := secret.OpenVault(filepath.Join(cfg.DataDir, "secrets"))
	if err != nil {
		return err
	}
	usage := errors.New("usage: mark secret set NAME | mark secret list | mark secret delete NAME")
	if len(args) == 0 {
		return usage
	}
	switch args[0] {
	case "list":
		names, err := vault.Names()
		for _, n := range names {
			fmt.Println(n)
		}
		return err
	case "set":
		if len(args) != 2 {
			return usage
		}
		fmt.Printf("Value for %s (input is visible; paste and press Enter): ", args[1])
		value, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		value = strings.TrimRight(value, "\r\n")
		if value == "" {
			return errors.New("empty value")
		}
		if err := vault.Set(args[1], value); err != nil {
			return err
		}
		fmt.Println("Saved (encrypted for this Windows user).")
		return nil
	case "delete":
		if len(args) != 2 {
			return usage
		}
		return vault.Delete(args[1])
	}
	return usage
}

func gmailAuth(configPath string, args []string) error {
	cfg, err := loadConfig(configPath)
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errors.New("usage: mark gmail-auth ALIAS (aliases come from gmail.accounts in the config)")
	}
	if cfg.Gmail.Credentials == "" {
		return errors.New("set gmail.credentials in the config first (Google OAuth Desktop app client JSON)")
	}
	vault, err := secret.OpenVault(filepath.Join(cfg.DataDir, "secrets"))
	if err != nil {
		return err
	}
	gm, err := gmail.New(cfg.Gmail.Credentials, cfg.Gmail.Accounts, vault)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	err = gm.Authorize(ctx, args[0], func(u string) {
		fmt.Println("Opening the browser to authorize Gmail. If it doesn't open, visit:\n" + u)
		_ = desktop.Open(u)
	})
	if err == nil {
		fmt.Println("Gmail account", args[0], "connected.")
	}
	return err
}

func runConsole(configPath string, terminal bool) error {
	// The window lives in markw.exe, which has no console: a terminal tab left
	// open by this one would take the window, and Mark, down when closed.
	if !terminal && openWindowApp(configPath) {
		return nil
	}
	cfg, err := loadConfig(configPath)
	if err != nil {
		return err
	}
	if terminal {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return console.Run(ctx, cfg, os.Stdout)
	}
	showConsole(false) // the window is WebView2; the terminal only matters if it fails
	if err := console.RunWindow(cfg); err == nil {
		return nil
	} else {
		showConsole(true)
		fmt.Fprintln(os.Stderr, "window unavailable, using the terminal view:", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return console.Run(ctx, cfg, os.Stdout)
}
