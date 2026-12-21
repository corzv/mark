<p align="center">
  <img src="brand/mark-banner.png" alt="Mark's start screen: BIENVENIDO A, the MARK pixel wordmark with an amber shadow, ACCESO CONCEDIDO" width="100%">
</p>

**Mark** is a personal assistant you talk to on WhatsApp, or out loud at your desk. It runs on your own PC, links to a dedicated WhatsApp number as a device, and drives a live [Claude Code](https://claude.com/claude-code) session on your machine. You send a message from your phone; Mark codes, deploys, reads your email, writes to your team and sends you the result, and it asks you first before doing anything that can't be undone.

- **No server, no Meta API.** Everything runs on the PC. Nothing listens on the internet.
- **Short replies, like a teammate.** Several short messages instead of a wall of text, with progress as it works.
- **You stay in control.** Risky actions wait for your "yes". Critical ones need your authenticator code, and `/kill` stops everything.

<p align="center">
  <img src="docs/screenshots/conexiones.png" alt="Connections: a circuit board linking WhatsApp, Claude, GitHub, Vercel, Gmail and more to Mark, with the steps to fix what is missing" width="100%">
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
| **Media** | Voice notes are transcribed on your GPU with whisper.cpp (about 4 s; the model loads with the first note and leaves the GPU after a few idle minutes). Claude opens the images, documents and stickers you send (animated ones as a strip of frames, so it gets the joke), and sends files back. Replies are text unless you ask for audio. |
| **Your team** | People you add to the agenda talk to Mark directly, each in an isolated session limited by the permissions you tick ([Team access](#team-access)). Everyone else is forwarded to you. Mark also writes to your contacts from its own number ("Hi Alex, I'm Mark, Sam's assistant…") after your OK. |
| **Mark's window** | A desktop window (WebView2) instead of a terminal: the thread of every task with its tools and replies, approvals you can answer with your code, your to-dos and ideas, the state of every service and connection with a button to fix what is missing, your team, and your Claude accounts. Mark lives with it: opening it starts Mark, closing it stops Mark and everything it runs. |
| **To-dos and ideas** | Start a WhatsApp message or voice note with *anota*: Mark saves it without bothering Claude. `#idea` makes it an idea, `!urgente` flags it. Claude can list and close them too. |
| **Terminal** | Real terminals inside the window: PowerShell, cmd, Git Bash or Claude Code itself, in tabs, with a folder panel that follows where you `cd`, a composer you write in with the mouse and several lines, file paths you click to open in an editor, and `Ctrl+P` to open any file. Leave a Claude Code tab and take it to WhatsApp: you keep writing to the same session, and what it would ask in the terminal comes to you as an approval ([Terminal](#terminal)). |
| **Mark at the PC** | Tap `Ctrl+Alt+M` for a floating bar: type, or press 🎙. Hold `Ctrl+Alt+M` to talk, release to send. What you ask at the PC is answered on the bar (spoken too if you talked), never on WhatsApp. Talk over it to interrupt. |
| **Accounts** | Several Claude accounts (`/account`), one session per account and project (`/project`), resumed across restarts. |
| **Connections** | GitHub, Supabase, Linear, Railway or any MCP server, configured per service *and* per account, plus built-in multi-account Gmail. |
| **Secrets** | Encrypted with Windows DPAPI. Claude writes them into env files by name without seeing them in the conversation. |
| **Commits** | No AI attribution, ever: commands are scrubbed when approved, and a commit-msg hook strips any `Co-Authored-By` that slips through. Your repo's own hooks keep running. |

## Safety

Mark gives an AI hands on your computer, so the defaults are strict.

- **One owner, a team with permissions.** Only your number has full access. People in the agenda get an isolated session with the folders, CLIs and connections you gave them; sensitive actions need their own authenticator code; anyone else is forwarded to you, never obeyed.
- **Guard.** A Claude Code hook keeps every session off SSH keys, cloud CLI logins, browser profiles, Windows credential stores and Mark's own data, even for the read-only tools that never ask. Your personal folders (Documents, Downloads, Desktop…) need your OK; your projects don't.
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
| `/clear` | Wipe Claude's session and stop what it is doing; who Mark is and your settings stay |
| `/new` | Start a fresh session (waits for the task to finish) |
| `/account [name]` · `/project [name]` | List or switch |
| `/secret NAME VALUE` · `/secrets` | Store a secret, then delete your message · list names |
| `/totp <code>` | Activate the authenticator created by `mark totp-setup` |
| `/agenda` · `/agenda add NAME NUMBER` · `/agenda rm` | The people Mark knows (permissions and onboarding are given from the window) |
| `/suspend NAME\|todos` · `/resume NAME <code>` | Cut someone off at once · give access back |
| `/cut CONNECTION` · `/uncut CONNECTION <code>` | Switch a connection off for everyone, you included |
| `/catalog [CONNECTION]` | What each tool does: read, write or critical, with its MCP hints |
| `/term` · `/term N` · `/term off` | The window's terminals · follow terminal N from WhatsApp · let it go |
| `/k KEYS` · `/pantalla [N]` | Press keys in the followed terminal (`/k 1`, `/k esc`, `/k up enter`) · what a terminal shows |

To answer an approval, reply *si* or *no*, or send the 6-digit code for critical ones. Use *si 3* when several are open.

## Team access

Your team can message Mark's number and get things done without going through you. Each person gets a few permissions, ticked in the window's Agenda:

- **A folder**: read and edit inside it and its subfolders only. You choose which folders can be shared with `team_folders:` in the config (an org, a group of projects, Downloads…).
- **A folder**: also brings `git`, read-only in your folders (they are your working copies). To change code, Mark clones the repo into the person's own working folder, commits there as them (with their GitHub user, if you set it) and opens a PR; pushing to main, staging or production, or forcing, is refused.
- **GitHub organizations and Vercel teams**, one checkbox each (or all of them), through `gh` and `vercel`: one plain command at a time (no chaining, pipes, redirections or `$(...)`), run with your logins. Your personal GitHub and Vercel accounts are separate checkboxes, off unless you tick them.
- **Another CLI**: Railway or Supabase.
- **An MCP connection** you added.

How their requests are handled:

- **Free:** reading, opening issues and PRs, commenting, editing their files.
- **Their own code:** merging, reviewing or approving PRs, releases, workflows and every deploy (preview included) need the person's authenticator code. Mark asks them by itself; you're not asked, you get a line afterwards. Your own "ask me" rules become "their code" for them.
- **Only you:** deleting, renaming, inviting people, settings, secrets, and anything on your personal repos or accounts. Always refused for them.

More:

- **Nothing reaches them until you say so.** Adding someone tells them nothing: Mark knows them and can write to them when you ask (and introduces itself the first time). Their permissions start with **Send onboarding**: Mark introduces itself, says what they can ask for and sends a QR for their own authenticator. The QR is deleted from the chat for everyone when they activate it, or after 24 h if they don't (then it stops working). Their authenticator doesn't expire; send the onboarding again with *renew* to replace it.
- **Changes apply at once.** Permissions are read again on every tool call, by Mark's hook (which sees every call, reads included) and by its approval tool, so a session that remembers older permissions can't use them. Giving a new permission after the onboarding needs your code; taking one away doesn't.
- **You see every conversation.** What people send Mark and what Mark answers them is copied to your chat (authenticator codes excepted). The onboarding also asks them to save Mark's number as a contact, so WhatsApp doesn't treat it as spam.
- **The session is isolated:** none of your settings, CLAUDE.md, mail, notes or secrets; the file tools are confined to their folders and the guard still keeps credentials off limits.
- **Cuts:** `/suspend` one person or everyone, `/cut` a connection, or `/kill` everything. Giving access back needs your code. Mark suspends someone on its own after 5 blocked attempts in 10 minutes, 30 changes in an hour, or 3 wrong codes.
- **The agenda** (names, numbers, permissions) lives in Mark's local database, never in the config or the repo. `/agenda add Sam +52 1 55 1234 5678` works from WhatsApp too.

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

When Mark starts it opens its own window, and Mark lives with it: closing the window stops Mark, Claude, the team's sessions and their MCP servers, so the memory is freed. Opening it again from the Start menu (**Mark**), with `markw.exe` or with `mark console` starts Mark. To keep Mark running with the window closed (to reach it from your phone while away), set `desktop.keep_running: true`.

## Mark's window

A native window (WebView2) with six views. Switch with the status line at the bottom or `Alt+1` to `Alt+6`, and press `Ctrl+K` to ask Mark something from any view. Commands work there too: `/clear`, `/status` and the rest answer in the window, not on WhatsApp.

- **Terminal.** Your terminals, the first view ([below](#terminal)).
- **Thread.** Every task with where it came from (WhatsApp, voice, the bar), the tools it ran and what Mark answered. Approvals and questions show up in place: type your code or pick an option.
- **To-dos.** What you saved with *anota*, urgent first, plus your ideas.
- **Connections.** A circuit board of everything Mark can use. Each trace is a real check, redone every 5 minutes, and packets flow along the live ones (faster while Claude works); what is missing comes with its steps and the command to fix it.
- **Agenda.** The people Mark knows. Add anyone with their WhatsApp number (they aren't told), tick their permissions, and send the onboarding when you're ready; you see whether their authenticator is active. Suspend or remove them, cut a connection for everyone, and create MCP connections (with their token, kept encrypted, saved in `~/.mark/team.yaml` so your `config.yaml` is never rewritten). Sending the onboarding asks for your authenticator code.
- **System.** Each service with its last hour of activity, Claude's limits, today's turns and cost, memory, and the kill switch.

<p align="center">
  <img src="docs/screenshots/hilo.png" alt="Mark's window, the thread: tasks with their tools and replies, and a critical approval waiting for the authenticator code" width="100%">
  <br><sub>Thread</sub>
</p>

### Terminal

A terminal that works by folder, not by project. Each tab is a real Windows pseudo console (ConPTY) drawn with xterm.js, so `claude`, `vim`, `htop` or a build behave as in any terminal.

- **Folders.** The panel on the left follows the folder of the active tab (PowerShell and cmd report it; Mark loads a small integration that wraps your own prompt, oh-my-posh included). Browse anywhere without moving the shell, pin places, and double-click a folder or press its `cd` to go there. `+` opens a new tab in it.
- **Composer.** A text box under the terminal where the mouse works: click to move the cursor, select, write several lines (`Shift+Enter`), and `Enter` sends it as one paste. It's how you write long prompts to Claude Code. History with `↑`/`↓`; with it empty, `Ctrl+C`, `Tab` and the arrows go to the terminal. ``Ctrl+` `` switches between the composer and the terminal.
- **Files.** Paths printed in the terminal (`src/app.ts:42:7`, `C:\…\main.go`) open in an editor beside it on click, at that line. `Ctrl+P` finds any file under the tab's folder. The editor keeps the file's line endings, saves with `Ctrl+S` and reloads files changed on disk (by Claude, git or a formatter), or warns when you have unsaved edits.
- **Commands.** With shell integration every prompt is a mark: `Ctrl+↑`/`Ctrl+↓` jump between commands, and failed ones show red on the scrollbar. `Ctrl+Shift+F` searches the output.
- **Claude Code in a tab.** *New tab ▾ → Claude Code here* starts it on your current account, with Mark's guard and git hooks.
- **Take it with you.** Press the WhatsApp button on a tab (or send `/term N`) and Mark writes to you: from then on your messages, voice notes and files go to that terminal. For Claude Code you get its replies and a line per tool from the session's transcript, and while WhatsApp follows it every tool call goes through Mark's policy, so what is risky waits for your *si* or your code as in Mark's own sessions. Claude's multiple-choice questions arrive numbered: answer with `/k 1`. In a shell you get each command's output when the prompt comes back. `/pantalla` shows what the terminal shows; `/term off` gives it back.
- **Light.** A terminal lives while its tab is open: closing the tab, or Mark, ends it and everything it started (a Windows job, so nothing is left behind even if Mark is killed). Nothing runs in the background on its own.

Keys: `Ctrl+Shift+T` new tab · `Ctrl+Shift+W` close · `Ctrl+Tab` / `Ctrl+1…9` switch · `Ctrl+B` folder panel · `Ctrl+P` open file · `Ctrl+=`/`Ctrl+-` text size · `Ctrl+C` copies with a selection, interrupts without one · `Ctrl+V` pastes.

The default shell is PowerShell 7 (then Windows PowerShell); set `terminal.shell` in the config to change it. The view's code is in [`web/`](web): `npm install && npm run build` there after changing it (the build is committed, so `go build` needs no Node).

<p align="center">
  <img src="docs/screenshots/sistema.png" alt="System: Claude limits, today's usage, memory and every service with its last hour of activity" width="100%">
  <br><sub>System</sub>
</p>

The account and project at the top left are selectors. The account menu shows each Claude account with its login, switches between them, adds one (it opens a terminal with `claude auth login` for its own folder, `~/.claude-NAME`), picks up `~/.claude-*` folders already signed in on the PC, and removes one from Mark without touching its folder. Accounts are written to `claude.accounts` in your config; only those lines change, comments stay.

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
| [`internal/grants`](internal/grants) · [`internal/access`](internal/access) · [`internal/catalog`](internal/catalog) | The team's permissions and levels, and what each connection's tools do |
| [`internal/guard`](internal/guard) | The hook that keeps Claude off credentials and personal folders |
| [`internal/gitguard`](internal/gitguard) | Attribution scrubbing and git hooks |
| [`internal/term`](internal/term) · [`internal/termlink`](internal/termlink) · [`web`](web) | The window's terminals (ConPTY), WhatsApp following one of them, and the terminal view (xterm.js, CodeMirror) |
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
- Team sessions run on the default Claude account. Connections you give people should use tokens made for Mark with the least scope that works, so `/cut` plus revoking that one token ends any leak. OAuth-only services added with `claude mcp add` aren't available to them.
- Claude Code attaches the signed-in account's email to every session, the team's included.
- The guard reads shell commands as text. It stops the obvious paths, but it is not a sandbox.

---

Private project by [@corzv](https://github.com/corzv). All rights reserved.
