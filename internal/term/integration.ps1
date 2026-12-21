# Mark's shell integration for PowerShell. It tells Mark's terminal the current
# folder (OSC 7) and where each prompt and command starts and ends (OSC 133), so
# the window can follow the folder, split the output into blocks and know when a
# command is running. It wraps your own prompt (oh-my-posh, starship…) unchanged,
# or, with MARK_BLOCKS=1, replaces it with a Warp-style header: the folder, dim,
# on its own line, and the command typed below it (Mark's input writes it).
if ($global:__MarkIntegrated) { return }
$global:__MarkIntegrated = $true
$global:__MarkPrompt = $function:prompt
$global:__MarkHist = -1

function global:prompt {
    $ok = $?
    $code = if ($ok) { 0 } elseif ($global:LASTEXITCODE) { $global:LASTEXITCODE } else { 1 }
    $e = [char]27; $a = [char]7
    $out = ''
    $h = Get-History -Count 1
    $id = if ($h) { $h.Id } else { 0 }
    if ($global:__MarkHist -ne -1) {
        if ($id -ne $global:__MarkHist) { $out += "$e]133;D;$code$a" } else { $out += "$e]133;D$a" }
    }
    $global:__MarkHist = $id
    $loc = $executionContext.SessionState.Path.CurrentLocation
    if ($loc.Provider.Name -eq 'FileSystem') {
        $p = (($loc.ProviderPath -replace '\\', '/') -split '/' | ForEach-Object { [uri]::EscapeDataString($_) }) -join '/'
        $out += "$e]7;file://localhost/$p$a"
    }
    # The tab's Claude account, as your account commands set it (OSC 1337).
    $acct = "$env:CLAUDE_ACCOUNT"; $cdir = "$env:CLAUDE_CONFIG_DIR"
    if (-not $acct -and $cdir) { $acct = (Split-Path $cdir -Leaf) -replace '^\.claude-?', '' }
    $out += "$e]1337;MarkAccount=$acct;$cdir$a"
    if ($env:MARK_BLOCKS -eq '1') {
        $path = $loc.ProviderPath
        if ($path -and $HOME -and $path.StartsWith($HOME, [StringComparison]::OrdinalIgnoreCase)) { $path = '~' + $path.Substring($HOME.Length) }
        if (-not $path) { $path = "$loc" }
        # Nothing shows while it waits: Mark's input is the prompt, as in Warp.
        # The header (the folder) goes above the command once one runs
        # (PSConsoleHostReadLine below); 133;P tells Mark the shell is waiting.
        $global:__MarkHeader = $path
        return "$out$e]133;P$a"
    }
    $out += "$e]133;A$a"
    $p = & $global:__MarkPrompt
    "$out$p$e]133;B$a"
}
$global:__MarkPrompts = 0

# __MarkRedraw clears the screen and runs the profile again, so a banner drawn
# for the old width is centered again after the window grows (the window only
# asks before you ran anything). It stays out of the history.
function global:__MarkRedraw {
    Clear-Host
    $global:__MarkPrompts = 0
    if ($PROFILE -and (Test-Path $PROFILE)) { . $PROFILE }
    # A profile that sets its own prompt gets wrapped again, as on start.
    if ("$function:prompt" -ne "$global:__MarkOwnPrompt") {
        $global:__MarkPrompt = $function:prompt
        Set-Item function:global:prompt $global:__MarkOwnPrompt
    }
    __MarkWrapClaude # the profile may have defined claude again
    __MarkReadLineLook # and set PSReadLine its own way
}
$global:__MarkOwnPrompt = $function:prompt

# __MarkWrapClaude makes the claude you type here (your own function, alias or
# the app) start with Mark's terminal hook (MARK_CLAUDE_SETTINGS), so Mark knows
# the session and WhatsApp can follow it. Subcommands (auth, mcp…) go untouched.
function global:__MarkWrapClaude {
    if (-not $env:MARK_CLAUDE_SETTINGS -or -not (Test-Path $env:MARK_CLAUDE_SETTINGS)) { return }
    $c = Get-Command claude -ErrorAction SilentlyContinue | Select-Object -First 1
    if (-not $c -or ($c.CommandType -eq 'Function' -and "$($c.ScriptBlock)" -match '__MarkClaudeInner')) { return }
    $global:__MarkClaudeInner = if ($c.CommandType -eq 'Function') { $c.ScriptBlock } else { $c }
    function global:claude {
        $sub = $args.Count -gt 0 -and "$($args[0])" -match '^(auth|mcp|config|doctor|update|upgrade|install|setup-token|plugin|migrate-installer|-v|--version|-h|--help)$'
        if ($sub) { & $global:__MarkClaudeInner @args } else { & $global:__MarkClaudeInner --settings $env:MARK_CLAUDE_SETTINGS @args }
    }
}
__MarkWrapClaude

# Use-ClaudeAccount gives this tab a Claude account (its CLAUDE_CONFIG_DIR, ""
# for Claude's own ~/.claude): what Mark's account selector types. The prompt
# then tells Mark, which shows it on the tab.
function global:Use-ClaudeAccount([string]$Name, [string]$Dir) {
    if ($Dir) { $env:CLAUDE_CONFIG_DIR = $Dir } else { Remove-Item Env:CLAUDE_CONFIG_DIR -ErrorAction SilentlyContinue }
    $env:CLAUDE_ACCOUNT = $Name
    Write-Host "This tab uses the Claude account: $Name" -ForegroundColor Cyan
}
if (Get-Command Set-PSReadLineOption -ErrorAction SilentlyContinue) {
    try { Set-PSReadLineOption -AddToHistoryHandler { param($line) -not ($line.StartsWith('__MarkRedraw') -or $line.StartsWith('Use-ClaudeAccount ')) } } catch {}
}
# __MarkReadLineLook sets PSReadLine for Mark's blocks: the command line in
# bold, as Warp shows it, and no predictions of its own. Mark's input suggests
# from the history itself, and PSReadLine's list view draws rows under the line
# as the command is typed: the screen scrolls for them and they stay blank.
function global:__MarkReadLineLook {
    if ($env:MARK_BLOCKS -ne '1' -or -not (Get-Command Set-PSReadLineOption -ErrorAction SilentlyContinue)) { return }
    $e = [char]27
    try { Set-PSReadLineOption -Colors @{ Command = "$e[1;38;2;229;192;123m"; Default = "$e[1;97m"; Parameter = "$e[38;2;160;160;160m"; String = "$e[38;2;152;195;121m" } } catch {}
    try { Set-PSReadLineOption -PredictionSource None } catch {}
}
__MarkReadLineLook

if (Get-Command PSConsoleHostReadLine -ErrorAction SilentlyContinue) {
    $global:__MarkReadLine = $function:PSConsoleHostReadLine
    function global:PSConsoleHostReadLine {
        $line = & $global:__MarkReadLine
        $e = [char]27; $a = [char]7
        if ($env:MARK_BLOCKS -eq '1') {
            if ($line.Length -eq 0) {
                # Nothing run: back up to the empty line it waited on, no block.
                [Console]::Write("$e[A")
            } else {
                # The command was typed on an empty line. Put the block's header
                # above it: make room below first (so nothing is pushed off the
                # screen), go up over the command, insert the header's lines
                # (two blank ones between blocks, where the window draws the
                # rule), write it, and come back under the command.
                $w = [Math]::Max(1, $Host.UI.RawUI.BufferSize.Width)
                $cp = 0; try { $cp = "$((Get-PSReadLineOption).ContinuationPrompt)".Length } catch {}
                $n = 0; $i = 0
                foreach ($l in ($line -split "\r?\n")) {
                    $len = $l.Length + $(if ($i++) { $cp } else { 0 })
                    $n += [Math]::Max(1, [int][Math]::Ceiling($len / $w))
                }
                $k = if ($global:__MarkPrompts++) { 3 } else { 1 }
                [Console]::Write("`r" + ("`n" * $k) + "$e[$($n + $k)A$e[$($k)L" + ("`n" * ($k - 1)) +
                    "$e]133;A;late$a$e[38;5;245m$global:__MarkHeader$e[0m$e]133;B;late$a`r$e[$($n + 1)B")
            }
        }
        [Console]::Write("$e]133;C$a")
        $line
    }
}
