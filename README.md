# Mark

Personal assistant you talk to over WhatsApp (or by voice at the PC). Mark runs on your PC,
links to a dedicated WhatsApp number as a device (no Meta API), and drives a live Claude Code
session on your machine, so Claude can work for you while you're away: code, deploy, email,
message your team, with your approval for anything risky.

```
You ── WhatsApp ──▶ mark (Go) ──▶ Claude Code (headless, stream-json, your account)
 └─ voice at PC ──┘    │  ▲            │
                       │  └── MCP "mark": approve · ask_user · send_file · send_voice ·
                       │       send_message · show_on_screen · gmail_* · secrets
                       ├─ policy + TOTP approvals, git hooks, kill switch, ntfy alerts
                       └─ SQLite: state, sessions, audit log      + your MCP connections
```

Architecture diagram: https://app.euml.dev/?d=51e457c4-c88d-4454-a829-eb9de173bfd5

## Features

- **WhatsApp link** by QR; only the owner's number gives orders (phone or LID addressing).
- **Live Claude session** per account + project, resumed across restarts. Messages sent while
  Claude works are injected into the running task, so you can steer it.
- **Chat-style replies**: short paragraphs as separate messages, WhatsApp formatting,
  throttled `⚙️` progress, typing indicator.
- **Approvals** via `--permission-prompt-tool`: a policy decides `allow | ask | totp | deny`.
  Built-ins guard `rm -r`, force pushes, `reset --hard`, prod deploys, destructive SQL, deletes,
  emails and messages to others. Critical ones need your authenticator code; 3 bad codes trigger
  the kill switch. Approvals warn when Claude has read external content (prompt injection).
- **Questions** from Claude arrive as WhatsApp polls (or numbered text).
- **No AI attribution** in commits/PRs: commands are scrubbed at approval time and a commit-msg
  hook (scoped to Claude's processes, chaining to your repo hooks) strips trailers anyway.
- **Media**: voice notes transcribed locally (whisper.cpp on the GPU), images and documents read
  by Claude, files sent back with `send_file`. Replies are text unless you ask for audio.
- **Team messages**: Mark writes to contacts from its number after your "si"; their replies are
  forwarded to you and only reach Claude as untrusted data.
- **Desktop voice**: hold `Ctrl+Alt+M`, speak, release; Mark answers out loud (edge-tts) and can
  open files/URLs on screen. Talking interrupts it.
- **Secrets** encrypted with DPAPI; Claude writes them into env files by name.
- **Connections** per service and account (GitHub, Supabase, Linear, Railway…), plus built-in
  multi-account Gmail.
- **Kill switch** `/kill`, persisted across restarts; resume needs your code. Alerts via ntfy.

## Setup

1. Install Go 1.27+, Claude Code and ffmpeg; log in to each Claude account once:
   ```powershell
   $env:CLAUDE_CONFIG_DIR = "$HOME\.claude-personal"; claude
   ```
2. Configure: `mkdir $HOME\.mark; copy config.example.yaml $HOME\.mark\config.yaml`, then edit.
3. Voice (optional): `.\scripts\setup-voice.ps1` and fill the `voice:` section.
4. Install and start: `.\scripts\install.ps1`. It builds to `~/.mark/bin`, registers the
   "Mark" scheduled task (at logon, hidden) and starts it. The task runs a supervisor that
   restarts Mark if it exits (backoff up to 5 min). Logs: `~/.mark/mark.log`,
   `~/.mark/supervisor.log`. Stop on purpose: `~/.mark/bin/stop-mark.ps1`; start again:
   `Start-ScheduledTask -TaskName Mark`.
5. Link WhatsApp: a page opens with a QR; scan it from **Mark's phone**
   (WhatsApp → Linked devices). The page refreshes itself.
6. Authenticator: `~/.mark/bin/mark.exe totp-setup` opens a QR page; scan it with your app and
   send Mark `/totp <code>` on WhatsApp.
7. Gmail (optional): `mark gmail-auth <alias>` per account. Tokens for connections:
   `mark secret set NAME` (or `/secret NAME VALUE` on WhatsApp).

Mark runs at logon, not as a Windows service: services have no desktop, which breaks the
hotkey, the speakers and browser automation.

## Chat commands

| Command | What it does |
|---|---|
| `/status` | State, task, account, project, session, usage (5h/7d), pending approvals |
| `/stop` | Cancel the current task (the session stays) |
| `/kill` | Kill everything and pause Mark; alerts you |
| `/start <code>` | Resume after `/kill` (authenticator code) |
| `/new` | Fresh Claude session for the current account + project |
| `/account [name]` · `/project [name]` | List or switch |
| `/secret NAME VALUE` · `/secrets` | Store a secret (then delete your message) · list names |
| `/totp CODE` | Activate the authenticator created by `mark totp-setup` |
| `/help` | Command list |

Approvals: reply `si` / `no`, or the 6-digit code for critical ones; `si 3` targets #3.

## Development

```powershell
go test ./...
# Real Claude Code end to end (costs a little):
$env:MARK_SMOKE = "1"; $env:MARK_SMOKE_CONFIG_DIR = "$HOME\.claude-personal"
go test ./internal/... -run Smoke -v
# Voice round trip (edge-tts → whisper):
$env:MARK_VOICE = "1"; $env:MARK_WHISPER_CLI = "..."; $env:MARK_WHISPER_MODEL = "..."
go test ./internal/voice -v
```

```
cmd/mark              entry point and CLI subcommands
internal/wa           WhatsApp link (whatsmeow): owner vs contacts, media, polls, files
internal/bridge       live session, replies, approvals, questions, commands, media, contacts
internal/claude       Claude Code process (stream-json in/out)
internal/mcpserver    Mark's MCP tools for Claude
internal/policy       approval rules        internal/gitguard   attribution scrubbing + hooks
internal/totp         authenticator codes   internal/secret     DPAPI files + vault
internal/voice        whisper.cpp + edge-tts internal/desktop   push-to-talk, speech, open
internal/gmail        multi-account Gmail   internal/connections per-account MCP config
internal/chat         markdown → WhatsApp   internal/store      SQLite state + audit
internal/alert        ntfy                  internal/config     YAML config
```

Known limits: Claude Code auto-approves commands it considers read-only (e.g. `echo`, `ls`), so
those never reach the policy. Secrets written to env files can still be read by Claude if it opens
the file. WhatsApp via a linked device is unofficial: keep volume low and the number warm.
