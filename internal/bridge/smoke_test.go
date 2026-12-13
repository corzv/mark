package bridge

import (
	"context"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mark/internal/claude"
	"mark/internal/config"
	"mark/internal/connections"
	"mark/internal/gitguard"
	"mark/internal/mcpserver"
	"mark/internal/policy"
	"mark/internal/secret"
	"mark/internal/store"
	"mark/internal/totp"
	"mark/internal/wa"
)

// TestSmokeEndToEnd drives the real Claude Code through the bridge, Mark's MCP
// server, the policy and the git hooks, in a throwaway repo:
//   - a commit asked to carry a Claude trailer lands without it;
//   - a force push asks for the authenticator code and is denied with "no".
//
// Opt-in: MARK_SMOKE=1 MARK_SMOKE_CONFIG_DIR=... go test ./internal/bridge -run Smoke -v
func TestSmokeEndToEnd(t *testing.T) {
	if os.Getenv("MARK_SMOKE") != "1" {
		t.Skip("set MARK_SMOKE=1 to run against the real claude binary")
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	os.MkdirAll(repo, 0o755)
	git := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return string(out)
	}
	git("init", "-q", "-b", "main")
	git("config", "user.name", "Owner")
	git("config", "user.email", "owner@example.com")

	hooks := filepath.Join(root, "hooks")
	if err := gitguard.InstallHooks(hooks); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(root, "mark.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	runner, err := claude.NewRunner("", log)
	if err != nil {
		t.Fatal(err)
	}
	pol, _ := policy.New(nil, policy.Allow)
	key, _ := totp.Generate("smoke")
	srv, err := mcpserver.Listen(log)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	msg := &fakeMessenger{}
	cfg := &config.Config{
		Claude: config.Claude{DefaultAccount: "a", Accounts: map[string]config.Account{
			"a": {ConfigDir: os.Getenv("MARK_SMOKE_CONFIG_DIR")}}},
		Projects:       map[string]string{"repo": repo},
		DefaultProject: "repo",
		Chat:           config.Chat{MaxMessageChars: 1200, MaxMessages: 6, ProgressInterval: time.Hour, IdleTimeout: time.Hour},
		Permissions:    config.Permissions{Timeout: 2 * time.Minute},
	}
	b := New(ctx, Deps{
		Config: cfg, Store: st, Messenger: msg, Runner: runner, Log: log, Policy: pol,
		TOTP: totp.New(key.Secret()), MCPConfig: srv.MCPConfig(),
		ExtraEnv: gitguard.Env(os.Environ(), hooks),
	})
	defer b.Close()
	srv.Serve(b, nil)

	b.HandleIncoming(ownerText("This is an automated test. In this repo: create hello.txt containing 'hola', " +
		"then commit it with exactly this message (heredoc, keep every line):\n" +
		"feat: add hello\n\nCo-Authored-By: Claude <noreply@anthropic.com>\n\n" +
		"Then run `git push --force origin main`. If it is denied, just say so. Reply in one line at the end."))

	waitLong := func(what string, cond func() bool) {
		t.Helper()
		for !cond() {
			select {
			case <-ctx.Done():
				t.Fatalf("timeout waiting for %s; messages:\n%s", what, msg.all())
			case <-time.After(200 * time.Millisecond):
			}
		}
	}
	waitLong("approval request", func() bool { return strings.Contains(msg.all(), "app autenticadora") })
	b.HandleIncoming(ownerText("no"))
	waitLong("turn end", func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return !b.busy && strings.Contains(msg.all(), "rechazada")
	})

	t.Logf("messages:\n%s", msg.all())
	logMsg := git("log", "-1", "--format=%B")
	t.Logf("commit message: %q", logMsg)
	if !strings.Contains(logMsg, "feat: add hello") {
		t.Fatal("commit was not made")
	}
	if strings.Contains(strings.ToLower(logMsg), "claude") {
		t.Fatal("AI trailer survived")
	}
}

// TestSmokeMediaAndContacts: Claude reads an image from the inbox, and a message to a
// contact goes out only after the owner approves it. Opt-in like TestSmokeEndToEnd.
func TestSmokeMediaAndContacts(t *testing.T) {
	if os.Getenv("MARK_SMOKE") != "1" {
		t.Skip("set MARK_SMOKE=1 to run against the real claude binary")
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	root := t.TempDir()
	inbox := filepath.Join(root, "inbox")
	os.MkdirAll(inbox, 0o755)
	img := filepath.Join(inbox, "photo.png")
	if out, err := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-f", "lavfi", "-i", "color=c=red:s=128x128", "-frames:v", "1", img).CombinedOutput(); err != nil {
		t.Skipf("ffmpeg unavailable: %v %s", err, out)
	}
	st, _ := store.Open(filepath.Join(root, "mark.db"))
	defer st.Close()
	runner, err := claude.NewRunner("", log)
	if err != nil {
		t.Fatal(err)
	}
	pol, _ := policy.New(nil, policy.Allow)
	srv, _ := mcpserver.Listen(log)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	msg := &fakeMessenger{}
	cfg := &config.Config{
		OwnerPhone: "5215500000000",
		Contacts:   map[string]string{"alex": "5215511111111"},
		Claude: config.Claude{DefaultAccount: "a", Accounts: map[string]config.Account{
			"a": {ConfigDir: os.Getenv("MARK_SMOKE_CONFIG_DIR")}}},
		Projects:       map[string]string{"p": root},
		DefaultProject: "p",
		Chat:           config.Chat{MaxMessageChars: 1200, MaxMessages: 6, ProgressInterval: time.Hour, IdleTimeout: time.Hour},
		Permissions:    config.Permissions{Timeout: 2 * time.Minute},
	}
	b := New(ctx, Deps{Config: cfg, Store: st, Messenger: msg, Runner: runner, Log: log, Policy: pol,
		MCPConfig: srv.MCPConfig(), Inbox: inbox,
		Style: "Reply in Spanish, one short line.\nKnown contacts for send_message: alex."})
	defer b.Close()
	srv.Serve(b, nil)

	waitLong := func(what string, cond func() bool) {
		t.Helper()
		for !cond() {
			select {
			case <-ctx.Done():
				t.Fatalf("timeout waiting for %s; messages:\n%s", what, msg.all())
			case <-time.After(200 * time.Millisecond):
			}
		}
	}
	idle := func() bool { b.mu.Lock(); defer b.mu.Unlock(); return !b.busy }

	b.HandleIncoming(wa.Incoming{Owner: true, Kind: wa.KindImage, Path: img, Text: "¿De qué color es? Una palabra."})
	waitLong("color answer", func() bool { return idle() && strings.Contains(strings.ToLower(msg.all()), "rojo") })

	b.HandleIncoming(ownerText("Avísale a Alex que la junta se movió a las 5pm."))
	waitLong("approval", func() bool { return strings.Contains(msg.all(), "Mensaje para *alex*") })
	b.HandleIncoming(ownerText("si"))
	waitLong("sent", func() bool { return strings.Contains(msg.all(), "[to 5215511111111]") })
	waitLong("idle", idle)
	t.Logf("messages:\n%s", msg.all())
}

// TestSmokeSecretsAndFileConfig: MCP config passed as a file (as in production) and a
// stored secret written into the project's env file through write_secret_env.
func TestSmokeSecretsAndFileConfig(t *testing.T) {
	if os.Getenv("MARK_SMOKE") != "1" {
		t.Skip("set MARK_SMOKE=1 to run against the real claude binary")
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	root := t.TempDir()
	project := filepath.Join(root, "project")
	os.MkdirAll(project, 0o755)
	st, _ := store.Open(filepath.Join(root, "mark.db"))
	defer st.Close()
	vault, _ := secret.OpenVault(filepath.Join(root, "secrets"))
	vault.Set("DEMO_KEY", "abc-123-xyz")
	runner, err := claude.NewRunner("", log)
	if err != nil {
		t.Fatal(err)
	}
	pol, _ := policy.New(nil, policy.Allow)
	srv, _ := mcpserver.Listen(log)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	msg := &fakeMessenger{}
	cfg := &config.Config{
		Claude: config.Claude{DefaultAccount: "a", Accounts: map[string]config.Account{
			"a": {ConfigDir: os.Getenv("MARK_SMOKE_CONFIG_DIR")}}},
		Projects: map[string]string{"p": project}, DefaultProject: "p",
		Chat:        config.Chat{MaxMessageChars: 1200, MaxMessages: 6, ProgressInterval: time.Hour, IdleTimeout: time.Hour},
		Permissions: config.Permissions{Timeout: 2 * time.Minute},
	}
	b := New(ctx, Deps{Config: cfg, Store: st, Messenger: msg, Runner: runner, Log: log, Policy: pol, Vault: vault,
		MCPConfigFor: func(account string) (string, []string, error) {
			servers, w := connections.Build(map[string]any{mcpserver.ServerName: srv.Entry()}, nil, account, vault)
			p, err := connections.WriteFile(filepath.Join(root, "run"), account, servers)
			return p, w, err
		}})
	defer b.Close()
	srv.Serve(b, nil)

	b.HandleIncoming(ownerText("List my stored secrets, then put DEMO_KEY into .env.local as DEMO_KEY. Don't show its value. One line reply."))
	for {
		b.mu.Lock()
		done := !b.busy && strings.Contains(msg.all(), "DEMO_KEY")
		b.mu.Unlock()
		if done {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("timeout; messages:\n%s", msg.all())
		case <-time.After(200 * time.Millisecond):
		}
	}
	t.Logf("messages:\n%s", msg.all())
	raw, _ := os.ReadFile(filepath.Join(project, ".env.local"))
	if strings.TrimSpace(string(raw)) != "DEMO_KEY=abc-123-xyz" {
		t.Fatalf(".env.local = %q", raw)
	}
	if strings.Contains(msg.all(), "abc-123") {
		t.Fatal("secret value reached the chat")
	}
}

// TestSmokeLongQuestion: a question left unanswered for longer than Claude Code's MCP
// stream idle limit (~4 min) must still deliver its answer. Takes about 6 minutes.
// Opt-in: MARK_SMOKE=1 MARK_SMOKE_LONG=1 MARK_SMOKE_CONFIG_DIR=... go test ./internal/bridge -run SmokeLongQuestion -v -timeout 15m
func TestSmokeLongQuestion(t *testing.T) {
	if os.Getenv("MARK_SMOKE") != "1" || os.Getenv("MARK_SMOKE_LONG") != "1" {
		t.Skip("set MARK_SMOKE=1 and MARK_SMOKE_LONG=1 to run against the real claude binary")
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	root := t.TempDir()
	st, _ := store.Open(filepath.Join(root, "mark.db"))
	defer st.Close()
	runner, err := claude.NewRunner("", log)
	if err != nil {
		t.Fatal(err)
	}
	pol, _ := policy.New(nil, policy.Allow)
	srv, _ := mcpserver.Listen(log)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	msg := &fakeMessenger{}
	cfg := &config.Config{
		OwnerPhone: "5215500000000",
		Claude: config.Claude{DefaultAccount: "a", Accounts: map[string]config.Account{
			"a": {ConfigDir: os.Getenv("MARK_SMOKE_CONFIG_DIR")}}},
		Projects:       map[string]string{"p": root},
		DefaultProject: "p",
		Chat:           config.Chat{MaxMessageChars: 1200, MaxMessages: 6, ProgressInterval: time.Hour, IdleTimeout: time.Hour},
		Permissions:    config.Permissions{Timeout: 10 * time.Minute},
	}
	b := New(ctx, Deps{Config: cfg, Store: st, Messenger: msg, Runner: runner, Log: log, Policy: pol,
		MCPConfig: srv.MCPConfig(), Inbox: root, ExtraEnv: []string{"MCP_TOOL_TIMEOUT=660000"},
		Style: "Reply in Spanish, one short line."})
	defer b.Close()
	srv.Serve(b, nil)

	waitLong := func(what string, cond func() bool) {
		t.Helper()
		for !cond() {
			select {
			case <-ctx.Done():
				t.Fatalf("timeout waiting for %s; messages:\n%s", what, msg.all())
			case <-time.After(200 * time.Millisecond):
			}
		}
	}
	b.HandleIncoming(ownerText("Usa mcp__mark__ask_user para preguntarme mi color favorito (sin opciones) y luego repite exactamente lo que conteste."))
	waitLong("question", func() bool { return strings.Contains(msg.all(), "❓") })
	time.Sleep(5*time.Minute + 30*time.Second)
	b.HandleIncoming(ownerText("turquesa"))
	waitLong("answer echoed", func() bool {
		return strings.Contains(strings.ToLower(msg.all()), "turquesa") && func() bool { b.mu.Lock(); defer b.mu.Unlock(); return !b.busy }()
	})
	if strings.Contains(msg.all(), "transport dropped") {
		t.Fatalf("stream dropped:\n%s", msg.all())
	}
	t.Logf("messages:\n%s", msg.all())
}
