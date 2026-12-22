# Builds Mark, installs it to ~/.mark/bin and registers the "Mark" scheduled task that
# runs the supervisor at logon (hidden). Re-run after pulling changes; it restarts Mark
# (once installed, `mark update` does the same, tests included). Open terminals go on.
$ErrorActionPreference = "Stop"
$repo = Split-Path $PSScriptRoot -Parent
$bin = Join-Path $HOME ".mark\bin"
New-Item -ItemType Directory -Force $bin | Out-Null

Push-Location $repo
try {
    go build -o (Join-Path $bin "mark.new.exe") ./cmd/mark
    if ($LASTEXITCODE) { throw "go build failed" }
    # markw.exe is the window, built without a console so no terminal ever opens.
    go build -ldflags "-H=windowsgui" -o (Join-Path $bin "markw.new.exe") ./cmd/markw
    if ($LASTEXITCODE) { throw "go build failed" }
    & (Join-Path $bin "mark.new.exe") check
    if ($LASTEXITCODE) { throw "this build does not start with your config: run $bin\mark.new.exe check" }
} finally { Pop-Location }

# Stop the running instance and its supervisor, then swap the binary and scripts.
& (Join-Path $PSScriptRoot "stop-mark.ps1")
Start-Sleep -Milliseconds 500
Move-Item (Join-Path $bin "mark.new.exe") (Join-Path $bin "mark.exe") -Force
Move-Item (Join-Path $bin "markw.new.exe") (Join-Path $bin "markw.exe") -Force
[IO.File]::WriteAllText((Join-Path $HOME ".mark\source"), $repo) # where `mark update` builds from
Copy-Item (Join-Path $PSScriptRoot "start-mark.ps1"), (Join-Path $PSScriptRoot "stop-mark.ps1") $bin -Force

$pwsh = (Get-Command pwsh -ErrorAction SilentlyContinue).Source
if (-not $pwsh) { $pwsh = (Get-Command powershell).Source }
# conhost --headless gives the supervisor a console with no window. With Windows
# Terminal as the default terminal, -WindowStyle Hidden alone still opens an empty tab.
$action = New-ScheduledTaskAction -Execute "$env:WINDIR\System32\conhost.exe" `
    -Argument "--headless `"$pwsh`" -NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File `"$(Join-Path $bin 'start-mark.ps1')`""
$trigger = New-ScheduledTaskTrigger -AtLogOn -User $env:USERNAME
$settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries `
    -ExecutionTimeLimit ([TimeSpan]::Zero) -MultipleInstances IgnoreNew
Register-ScheduledTask -TaskName "Mark" -Action $action -Trigger $trigger -Settings $settings `
    -Description "Mark personal assistant (WhatsApp + Claude Code), supervised" -Force | Out-Null

# Start menu shortcut to reopen Mark's window.
$lnk = Join-Path ([Environment]::GetFolderPath("Programs")) "Mark.lnk"
$sh = New-Object -ComObject WScript.Shell
$sc = $sh.CreateShortcut($lnk)
$sc.TargetPath = Join-Path $bin "markw.exe"
$sc.Arguments = ""
$sc.IconLocation = "$(Join-Path $bin 'markw.exe'),0"
$sc.WorkingDirectory = Join-Path $HOME ".mark"
$sc.Description = "Mark: thread, to-dos and system status"
$sc.Save()

Start-ScheduledTask -TaskName "Mark"
Start-Sleep -Seconds 3
$p = Get-CimInstance Win32_Process -Filter "Name='mark.exe'" | Where-Object { $_.CommandLine -notmatch "console" }
if ($p) { Write-Host "Installed and running (PID $($p.ProcessId)). Log: $HOME\.mark\mark.log" }
else { Write-Warning "Installed, but Mark is not running yet; check $HOME\.mark\supervisor.log" }
