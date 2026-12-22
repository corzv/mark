<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="brand/mark-header-dark.svg">
    <img src="brand/mark-header-light.svg" alt="Mark: the app icon, a dark key with a pixel M and an amber light, beside the name in ANSI Shadow letters" width="560">
  </picture>
</p>

**Mark** is a personal assistant you talk to on WhatsApp, or out loud at your desk. It runs on your own PC, links to a dedicated WhatsApp number as a device, and drives a live [Claude Code](https://claude.com/claude-code) session on your machine. You send a message from your phone; Mark codes, deploys, reads your email, writes to your team and sends you the result, and it asks you first before doing anything that can't be undone.

- **No server, no Meta API.** Everything runs on the PC. Nothing listens on the internet.
- **Short replies, like a teammate.** Several short messages instead of a wall of text, with progress as it works.
- **You stay in control.** Risky actions wait for your "yes". Critical ones need your authenticator code, and `/kill` stops everything.

<p align="center">
  <img src="docs/screenshots/thread.png" alt="Mark's window, the thread: what each person asked and what Mark did and answered, with a production deploy waiting for the authenticator code" width="100%">
</p>

*Leer en español: [README.es.md](docs/README.es.md)*

---

## How it works

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/how-it-works-dark.svg">
    <img src="docs/how-it-works-light.svg" alt="Mark's architecture: you and your team write on WhatsApp, or you use the window, the floating bar or your voice; the bridge drives a live Claude Code session on your PC; every tool goes through the MCP Mark server and the policy, which asks you when needed; terminals run in their own process, and each person of the team has an isolated session with their own permissions" width="100%">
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
| **Mark's window** | A desktop window (WebView2) laid out like a code editor: real terminals and a file editor, every conversation with who asked and what Mark did, approvals you answer with your code, your to-dos and ideas, the state of every service and connection with how to fix what is missing, your team, and your Claude accounts. Mark lives with it: opening it starts Mark, closing it stops Mark and everything it runs. |
| **To-dos and ideas** | Start a WhatsApp message or voice note with *anota*: Mark saves it without bothering Claude. `#idea` makes it an idea, `!urgente` flags it. Claude can list and close them too. |
| **Terminal** | Real terminals inside the window: PowerShell, cmd, Git Bash or Claude Code itself, in tabs that come back after a restart, with one input you write in with the mouse and several lines, file paths you click to open in an editor, and `Ctrl+P` to open any file. Take a tab to WhatsApp and keep writing to the same session from your phone; what it would ask in the terminal comes to you as an approval ([Terminal](#terminal)). |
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
- **You see every conversation.** What people send Mark and what Mark answers them is in the window's thread, a tab per person (authenticator codes excepted). The onboarding also asks them to save Mark's number as a contact, so WhatsApp doesn't treat it as spam.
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

A native window (WebView2) with six views. Switch with the bar at the bottom or `Alt+1` to `Alt+6`. Side and bottom panels resize by dragging and hide with `Ctrl+B` and `Ctrl+J`.

`Ctrl+K` (`Ctrl+Shift+P` in the terminal) opens the command palette: go to a view, switch folder or account, run a command, or type anything to ask Mark. Commands answer in the window, not on WhatsApp. Notifications wait while you point at them, and the bell keeps the last ones.

The window is in English; what Mark writes on WhatsApp is in Spanish.

- **Terminal.** Your terminals, the first view ([below](#terminal)).
- **Thread.** Every conversation with Mark: yours and your team's, each person with their picture and color, and a tab to see only theirs. Under each request, the tools Mark ran and its answer; *Activity* lists every tool as a log. Approvals and questions show up in place: type your code or pick an option.
- **To-dos.** What you saved with *anota*, as a list with status, priority and tags. Open one to edit it, ask Mark about it and see where it came from.
- **Connections.** A board of everything Mark can use. Each wire is a real check, redone every 5 minutes; the *Problems* panel lists what is missing with its steps and the command to fix it.
- **Agenda.** The people Mark knows. Add anyone with their WhatsApp number (they aren't told), tick their permissions, and send the onboarding when you're ready; you see whether their authenticator is active and what they asked last. Suspend or remove them, cut a connection for everyone, and create MCP connections (with their token, kept encrypted, saved in `~/.mark/team.yaml` so your `config.yaml` is never rewritten). Sending the onboarding asks for your authenticator code.
- **System.** Claude's limits, each service with its last hour of activity, today's turns and cost, memory, and the kill switch.

<p align="center">
  <img src="docs/screenshots/connections.png" alt="Connections: WhatsApp, Claude, GitHub, Vercel, Gmail and more wired to Mark, and a problems panel with the steps and command to fix one" width="100%">
  <br><sub>Connections</sub>
</p>

<table>
  <tr>
    <td width="50%"><img src="docs/screenshots/todos.png" alt="To-dos grouped by status, with an editable note at the side"></td>
    <td width="50%"><img src="docs/screenshots/agenda.png" alt="Agenda: people with their access, authenticator and last message"></td>
  </tr>
  <tr>
    <td align="center"><sub>To-dos</sub></td>
    <td align="center"><sub>Agenda</sub></td>
  </tr>
</table>

### Terminal

A terminal that works by folder, not by project. Each tab is a real Windows pseudo console (ConPTY) drawn with xterm.js, so `claude`, `vim`, `htop` or a build behave as in any terminal. Mark brings Microsoft's current console, as Windows Terminal and VS Code do: the one in Windows drops pastes, `Shift+Enter`, progress and notifications (`MARK_SYSTEM_CONPTY=1` goes back to it).

- **Tabs.** Each one is a card with its folder and git branch, which you can color, pin, rename and drag. After a restart they open again in their folders, with their earlier output above.
- **One input.** Under the terminal, where the mouse works: click to move the cursor, select, write several lines (`Shift+Enter`), and `Enter` runs it. It suggests from your history as you type (`Tab` or `→` takes it). While a command runs you keep writing there: `Enter` leaves the next one in line, where you can see it or remove it, and it runs when the prompt is back; `Ctrl+C` stops what runs. The input steps aside only for a program that is reading the keyboard (vim, a menu, a question), and `Esc` gives it to one that did not ask. Several lines pasted at a prompt wait in the input too. `Ctrl+G` opens it again, which is how you write long prompts to Claude Code. `Ctrl+I` sends what you type to Mark instead.
- **Files.** *Editor* shows the folder's files, with their git state. Paths printed in the terminal (`src/app.ts:42:7`, `C:\…\main.go`) open on click, at that line, as tabs next to the terminal; `Ctrl+P` finds any file (`name:42` at that line) and `Ctrl+Shift+H` searches inside them. Files dropped on the terminal write their path. The editor keeps the file's line endings, saves with `Ctrl+S` and reloads files changed on disk (by Claude, git or a formatter), or warns when you have unsaved edits. Programs never run from a click.
- **Open with.** Pictures, PDFs, video and Markdown preview inside Mark; the preview button (`Ctrl+Shift+V`) shows a README in a panel beside its text, as you type. In the settings (`Ctrl+,`) you choose what opens each kind of file, code (Mark's editor, VS Code, Cursor, JetBrains… at the right line) and links (any browser you have), or add an app of your own; *Open with* is also in the menu of every file and link.
- **Code in color.** Keywords, types, functions, parameters, strings and keys each have their own color, with italics, brackets colored by depth and indent guides, in over 25 languages and in the code blocks of a preview. The settings change the palette (Monokai Pro, Spectrum, Ristretto, Dracula, VS Code) and the type size of code and terminals, each on its own.
- **Blocks.** With shell integration each command is a block with a rule above and how long it took: `Ctrl+↑`/`Ctrl+↓` jump between them, and failed ones show red on the scrollbar. `Ctrl+Shift+F` searches the output, and a right click copies a command or its output.
- **It calls you.** A long command that ends, or a program that asks for you, while you look at something else marks its tab and notifies you; progress shows on the tab.
- **Claude Code in a tab.** *Claude Code here*, in the new-tab menu, starts it on your current account, with Mark's guard and git hooks.
- **Take it with you.** Press the WhatsApp button in the top bar (or send `/term N`) and Mark writes to you: from then on your messages, voice notes and files go to that terminal. For Claude Code you get its replies and a line per tool from the session's transcript, and while WhatsApp follows it every tool call goes through Mark's policy, so what is risky waits for your *si* or your code as in Mark's own sessions. Claude's multiple-choice questions arrive numbered: answer with `/k 1`. In a shell you get each command's output when the prompt comes back. `/pantalla` shows what the terminal shows; `/term off` gives it back.
- **Independent of Mark.** The consoles live in a small process of their own. Restart Mark, update it, or let it crash: what runs in a terminal goes on, and the tab comes back with everything it printed meanwhile, down to what you were typing.
- **Light.** A terminal lives while its tab is open: closing the tab, or Mark's window, ends it and everything it started (a Windows job, so nothing is left behind). If Mark stops and does not come back in half an hour, its terminals end too.

Keys: `Ctrl+Shift+T` new tab · `Ctrl+Shift+W` close · `Ctrl+Tab` / `Ctrl+1…9` switch · `Ctrl+B` files panel · `Ctrl+P` or `Ctrl+Shift+O` open file · `Ctrl+Shift+H` search in files · `Ctrl+R` your commands · `Ctrl+,` settings · `Ctrl+=`/`Ctrl+-` text size · `Ctrl+C` copies with a selection, interrupts without one · `Ctrl+V` pastes. While a program runs, its `Ctrl` keys are its own (a setting); `Ctrl+G`, `Ctrl+Tab` and `Ctrl+Shift+…` stay Mark's.

The default shell is PowerShell 7 (then Windows PowerShell); set `terminal.shell` in the config to change it. The view's code is in [`web/`](web): `npm install && npm run build` there after changing it (the build is committed, so `go build` needs no Node).

<p align="center">
  <img src="docs/screenshots/terminal.png" alt="Terminals in tabs with their folder and branch, commands as blocks, and the input below" width="100%">
  <br><sub>Terminal</sub>
</p>

<p align="center">
  <img src="docs/screenshots/system.png" alt="System: Claude limits as rings, the last hour of each service, today and the kill switch" width="100%">
  <br><sub>System</sub>
</p>

The project (top left) and the account (top right) are selectors. The account menu shows each Claude account with its login, switches between them, adds one (it opens a terminal with `claude auth login` for its own folder, `~/.claude-NAME`), picks up `~/.claude-*` folders already signed in on the PC, and removes one from Mark without touching its folder. Accounts are written to `claude.accounts` in your config; only those lines change, comments stay.

Screenshots use made-up data.

### Identity

Mark looks like a terminal that grew up: a pixel wordmark cut from the *ANSI Shadow* figlet font, with its shadow in amber. Inside, it reads like a code editor: Monokai Pro's plum greys, dense rows, and text in [Geist and Geist Mono](https://vercel.com/font) (SIL Open Font License, shipped inside the binary). Color carries meaning only: yellow for Mark, what is selected and what is running, green for ready, red for what needs you, cyan for questions. The grainy pictures are drawn live from real numbers. Service logos are the real ones.

The app icon is a keycap with the pixel M, for the key you hold to talk. The 16 and 24 px versions are drawn by hand so the M stays sharp in the taskbar. Files are in [brand/](brand) and [assets/mark.ico](assets/mark.ico).

Mark runs when you log in to Windows, under a supervisor that restarts it if it ever exits. It is not a Windows service on purpose: services have no desktop, so the hotkey, the speakers and browser automation wouldn't work. Logs live in `~/.mark/mark.log`, `~/.mark/supervisor.log`, `~/.mark/terminals.log` and `~/.mark/update.log`. To stop it, run `~/.mark/bin/stop-mark.ps1`; to start it again, `Start-ScheduledTask -TaskName Mark`.

### Mark changes itself

Ask Mark for a change to itself and it edits its own source, builds it, runs its tests, installs it and restarts, then goes on with the same conversation and tells you how it went. Settings work the same way. From a terminal, Mark's included:

```powershell
~/.mark/bin/mark.exe update    # build, test, install and restart
~/.mark/bin/mark.exe restart   # only restart
```

Both are in the window's palette too (Ctrl+K), and `/restart` works on WhatsApp.

- **Nothing broken gets in.** A build that does not compile, fails a test or can't start with your config is not installed.
- **It undoes itself.** If the new Mark does not answer after the restart, or dies right away, the previous version (or the previous config) comes back on its own.
- **It waits.** The restart happens when the running task ends. Your terminals are not touched.
- **You decide.** Installing a new Mark asks for your authenticator code and shows what goes in; so do the settings that decide who Mark obeys or what it may do. Other settings ask for a yes. People in the agenda have none of these tools.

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
| [`internal/selfupdate`](internal/selfupdate) | Mark building, installing, restarting and configuring itself, with a way back |
| [`internal/term`](internal/term) · [`internal/termlink`](internal/termlink) · [`web`](web) | The window's terminals (ConPTY), WhatsApp following one of them, and the terminal view (xterm.js, CodeMirror) |
| [`internal/voice`](internal/voice) · [`internal/desktop`](internal/desktop) | whisper.cpp, edge-tts, the floating bar (WebView2) and push-to-talk |
| [`internal/gmail`](internal/gmail) · [`internal/connections`](internal/connections) | Multi-account Gmail and per-account MCP config |
| [`internal/secret`](internal/secret) · [`internal/totp`](internal/totp) | DPAPI vault and authenticator codes |

Pure Go, no cgo: SQLite is [modernc.org/sqlite](https://modernc.org/sqlite) and audio goes through ffmpeg.

## Development

```powershell
go test ./...

# The window in a real browser (Edge), with real terminals on throwaway data
cd web; npm test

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
