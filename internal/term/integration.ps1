# Mark's shell integration for PowerShell. It tells Mark's terminal the current
# folder (OSC 7) and where each prompt and command starts and ends (OSC 133), so
# the window can follow the folder, split the output into blocks and know when a
# command is running. It wraps your own prompt (oh-my-posh, starship…) unchanged.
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
    $out += "$e]133;A$a"
    $p = & $global:__MarkPrompt
    "$out$p$e]133;B$a"
}

if (Get-Command PSConsoleHostReadLine -ErrorAction SilentlyContinue) {
    $global:__MarkReadLine = $function:PSConsoleHostReadLine
    function global:PSConsoleHostReadLine {
        $line = & $global:__MarkReadLine
        [Console]::Write("$([char]27)]133;C$([char]7)")
        $line
    }
}
