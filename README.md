<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="brand/mark-logo-dark.png">
    <img src="brand/mark-logo.png" alt="MARK, in pixel letters with an amber shadow: personal assistant" width="460">
  </picture>
</p>

**Mark** is a personal assistant you talk to on WhatsApp, or out loud at your desk. It runs on your own PC, links to a dedicated WhatsApp number as a device, and drives a live [Claude Code](https://claude.com/claude-code) session on your machine. You send a message from your phone; Mark codes, deploys, reads your email, writes to your team and sends you the result, and it asks you first before doing anything that can't be undone.

- **No server, no Meta API.** Everything runs on the PC. Nothing listens on the internet.
- **Short replies, like a teammate.** Several short messages instead of a wall of text, with progress as it works.
- **You stay in control.** Risky actions wait for your "yes". Critical ones need your authenticator code, and `/kill` stops everything.

<p align="center">
  <img src="docs/screenshots/hilo.png" alt="Mark's window, the thread: tasks with their tools and replies, and a critical approval waiting for the authenticator code" width="100%">
</p>

*Leer en español: [README.es.md](docs/README.es.md)*

---

## How it works

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/how-it-works-dark.svg">
    <img src="docs/how-it-works-light.svg" alt="How Mark works: you write on WhatsApp or speak at the PC; mark drives a live Claude Code session on your PC; every tool call goes through the MCP mark server and the approval policy, which asks you when needed" width="100%">
  </picture>
</p>

<p align="center"><sub>Drawn with <a href="https://euml.dev">eUML</a>.</sub></p>

Mark keeps one Claude Code process alive per account and project. Your messages are written straight into it, so you can correct a task while it runs ("no, use the other table"). Every tool call goes through Mark's approval tool, where a policy decides what happens before anything touches your machine.

## What it does

| Area | What you get |
|---|---|
| **Chat** | Replies split into short WhatsApp messages, typing indicator, `⚙️` progress, markdown turned into WhatsApp formatting. |
| **Approvals** | A policy sorts every action into `allow`, `ask` (reply *si*), `totp` (authenticator code) or `deny`. Built-in rules cover `rm -r`, force pushes, `reset --hard`, production deploys, destructive SQL, deletes, emails and messages to other people. |
| **Questions** | When Claude needs a decision, you get a WhatsApp poll. Tap an option, or answer with text. |
| **Media** | Voice notes are transcribed on your GPU with whisper.cpp (about 4 s). Claude opens the images, documents and stickers you send (animated ones as a strip of frames, so it gets the joke), and sends files back. Replies are text unless you ask for audio. |
| **Your team** | Mark writes to your contacts from its own number ("Hi Alex, I'm Mark, Sam's assistant…"), after your OK. Their answers are forwarded to you and reach Claude only as untrusted data. |
| **Mark's window** | A desktop window (WebView2) instead of a terminal: the thread of every task with its tools and replies, approvals you can answer with your code, your to-dos and ideas, and the state of every service and connection with a button to fix what is missing. Closing it doesn't stop Mark. |
| **To-dos and ideas** | Start a WhatsApp message or voice note with *anota*: Mark saves it without bothering Claude. `#idea` makes it an idea, `!urgente` flags it. Claude can list and close them too. |
| **Mark at the PC** | Tap `Ctrl+Alt+M` for a floating bar: type, or press 🎙. Hold `Ctrl+Alt+M` to talk, release to send. What you ask at the PC is answered on the bar (spoken too if you talked), never on WhatsApp. Talk over it to interrupt. |
| **Accounts** | Several Claude accounts (`/account`), one session per account and project (`/project`), resumed across restarts. |
| **Connections** | GitHub, Supabase, Linear, Railway or any MCP server, configured per service *and* per account, plus built-in multi-account Gmail. |
| **Secrets** | Encrypted with Windows DPAPI. Claude writes them into env files by name without seeing them in the conversation. |
| **Commits** | No AI attribution, ever: commands are scrubbed when approved, and a commit-msg hook strips any `Co-Authored-By` that slips through. Your repo's own hooks keep running. |

## Safety

Mark gives an AI hands on your computer, so the defaults are strict.

- **One owner.** Only your number gives orders. Anyone else who writes to Mark is forwarded to you, never obeyed.
- **Prompt injection.** Emails, web pages and issues are treated as data. When Claude has read outside content in a session, every approval request warns you about it.
- **Authenticator.** Critical actions and resuming after `/kill` need a code from your authenticator app. Three wrong codes trigger the kill switch.
- **Kill switch.** `/kill` stops the running task and every process it started, rejects whatever is pending and keeps Mark paused across restarts.
- **Alerts outside WhatsApp.** Kills, critical approvals and bad codes go to [ntfy](https://ntfy.sh), so a stolen WhatsApp can't hide what happened.
- **Audit log.** Every message, turn and tool call is stored in SQLite.

## Commands

| Command | What it does |
|---|---|
| `/status` | State, current task, account, project, session, usage (5h/7d) and pending approvals |
| `/stop` | Cancel the current task; the session stays |
| `/kill` | Stop everything and pause Mark |
| `/start <code>` | Resume after `/kill` |
| `/new` | Start a fresh session |
| `/account [name]` · `/project [name]` | List or switch |
| `/secret NAME VALUE` · `/secrets` | Store a secret, then delete your message · list names |
| `/totp <code>` | Activate the authenticator created by `mark totp-setup` |

To answer an approval, reply *si* or *no*, or send the 6-digit code for critical ones. Use *si 3* when several are open.

## Set it up

Windows 11, [Go](https://go.dev) 1.27+, [Claude Code](https://claude.com/claude-code), ffmpeg, and a second WhatsApp number for Mark (an eSIM works).

```powershell
# 1. Log in once per Claude account
$env:CLAUDE_CONFIG_DIR = "$HOME\.claude-personal"; claude

# 2. Configure
mkdir $HOME\.mark; copy config.example.yaml $HOME\.mark\config.yaml   # then edit it

# 3. Voice (optional): whisper.cpp with CUDA, the model and edge-tts
.\scripts\setup-voice.ps1

# 4. Build, install and start (runs at every logon, supervised)
.\scripts\install.ps1
```

A page opens with a QR code: scan it from **Mark's phone** (WhatsApp → Linked devices). Then run `~/.mark/bin/mark.exe totp-setup`, scan the second QR with your authenticator app, and send Mark `/totp <code>`.

Optional extras:

```powershell
mark gmail-auth personal          # connect a Gmail account (one per alias)
mark secret set github_personal   # store a token for a connection
```

When Mark starts it opens its own window. Close it whenever you like; Mark keeps running in the background. Reopen it from the Start menu (**Mark**) or with `mark console`.

## Mark's window

A native window (WebView2) with four views. Switch with the status line at the bottom or `Alt+1` to `Alt+4`, and press `Ctrl+K` to ask Mark something from any view.

- **Thread.** Every task with where it came from (WhatsApp, voice, the bar), the tools it ran and what Mark answered. Approvals and questions show up in place: type your code or pick an option.
- **To-dos.** What you saved with *anota*, urgent first, plus your ideas.
- **Connections.** A circuit board of everything Mark can use. Each trace is a real check, redone every 5 minutes; what is missing comes with its steps and the command to fix it.
- **System.** Each service with its last hour of activity, Claude's limits, today's turns and cost, memory, and the kill switch.

<table>
  <tr>
    <td width="50%"><img src="docs/screenshots/splash.png" alt="Start screen: the MARK wordmark and every service coming up"></td>
    <td width="50%"><img src="docs/screenshots/conexiones.png" alt="Connections: a circuit board linking GitHub, Vercel, Gmail and more to Mark, with the steps to fix what is missing"></td>
  </tr>
  <tr>
    <td align="center"><sub>Start</sub></td>
    <td align="center"><sub>Connections</sub></td>
  </tr>
  <tr>
    <td colspan="2"><img src="docs/screenshots/sistema.png" alt="System: Claude limits, today's usage, memory and every service with its last hour of activity"></td>
  </tr>
  <tr>
    <td colspan="2" align="center"><sub>System</sub></td>
  </tr>
</table>

The window keeps to its layout when resized: wide screens center the content, and it won't shrink below what fits. Screenshots use made-up data.

### Identity

Mark looks like a terminal that grew up: a pixel wordmark cut from the *ANSI Shadow* figlet font, extruded in amber over warm black. Text is set in [Geist and Geist Mono](https://vercel.com/font), headings and numbers in [Silkscreen](https://fonts.google.com/specimen/Silkscreen); all three are under the SIL Open Font License and ship inside the binary. Color carries meaning only: amber for Mark and what is running, green for ready, red for what needs you, blue for questions. Service logos are the real ones.

<p align="center">
  <img src="brand/mark-icon.png" alt="Mark's app icon: a dark keycap with a pixel M and an amber light" width="96">
</p>

The app icon is a keycap with the pixel M, for the key you hold to talk. The 16 and 24 px versions are drawn by hand so the M stays sharp in the taskbar. Files are in [brand/](brand) and [assets/mark.ico](assets/mark.ico).

Mark runs when you log in to Windows, under a supervisor that restarts it if it ever exits. It is not a Windows service on purpose: services have no desktop, so the hotkey, the speakers and browser automation wouldn't work. Logs live in `~/.mark/mark.log` and `~/.mark/supervisor.log`. To stop it, run `~/.mark/bin/stop-mark.ps1`; to start it again, `Start-ScheduledTask -TaskName Mark`.

Every setting is documented in [config.example.yaml](config.example.yaml).

## Under the hood

| Package | What it does |
|---|---|
| [`internal/wa`](internal/wa) | WhatsApp as a linked device ([whatsmeow](https://github.com/tulir/whatsmeow)): owner vs. contacts, media, polls, files |
| [`internal/bridge`](internal/bridge) | The core: live session, replies, approvals, questions, commands, media, contacts |
| [`internal/claude`](internal/claude) | Claude Code as a long-lived process, stream-json in and out |
| [`internal/mcpserver`](internal/mcpserver) | Mark's own MCP tools for Claude, over localhost HTTP with a bearer token |
| [`internal/policy`](internal/policy) | Approval rules |
| [`internal/gitguard`](internal/gitguard) | Attribution scrubbing and git hooks |
| [`internal/voice`](internal/voice) · [`internal/desktop`](internal/desktop) | whisper.cpp, edge-tts, the floating bar (WebView2) and push-to-talk |
| [`internal/gmail`](internal/gmail) · [`internal/connections`](internal/connections) | Multi-account Gmail and per-account MCP config |
| [`internal/secret`](internal/secret) · [`internal/totp`](internal/totp) | DPAPI vault and authenticator codes |

Pure Go, no cgo: SQLite is [modernc.org/sqlite](https://modernc.org/sqlite) and audio goes through ffmpeg.

## Development

```powershell
go test ./...

# End to end against the real Claude Code (costs a little)
$env:MARK_SMOKE = "1"; $env:MARK_SMOKE_CONFIG_DIR = "$HOME\.claude-personal"
go test ./internal/... -run Smoke -v

# Voice round trip: edge-tts → WhatsApp voice note → whisper
$env:MARK_VOICE = "1"; $env:MARK_WHISPER_CLI = "..."; $env:MARK_WHISPER_MODEL = "..."
go test ./internal/voice -v
```

## Good to know

- Claude Code approves commands it considers read-only (`ls`, `echo`…) on its own, so those never reach the policy.
- A secret written into an env file can still be read by Claude if it opens that file.
- WhatsApp through a linked device is unofficial. Keep the volume low, keep the number warm, and connect Mark's phone to the internet at least every two weeks.
- Services that only support OAuth (Vercel, Sentry) are added once per Claude account with `claude mcp add` and `/mcp`.

---

Private project by [@corzv](https://github.com/corzv). All rights reserved.
