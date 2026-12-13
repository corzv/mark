# Builds Mark, installs it to ~/.mark/bin and registers the "Mark" scheduled task that
# starts it at logon (hidden). Re-run after pulling changes; it restarts Mark.
$ErrorActionPreference = "Stop"
$repo = Split-Path $PSScriptRoot -Parent
$bin = Join-Path $HOME ".mark\bin"
New-Item -ItemType Directory -Force $bin | Out-Null

Push-Location $repo
try { go build -o (Join-Path $bin "mark.exe.new") ./cmd/mark } finally { Pop-Location }

# Stop the running instance, swap the binary.
Get-Process mark -ErrorAction SilentlyContinue | Where-Object { $_.Path -like "$bin*" } | Stop-Process -Force
Start-Sleep -Milliseconds 500
Move-Item (Join-Path $bin "mark.exe.new") (Join-Path $bin "mark.exe") -Force
Copy-Item (Join-Path $PSScriptRoot "start-mark.ps1") $bin -Force

$pwsh = (Get-Command pwsh -ErrorAction SilentlyContinue).Source
if (-not $pwsh) { $pwsh = (Get-Command powershell).Source }
$action = New-ScheduledTaskAction -Execute $pwsh `
    -Argument "-NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File `"$(Join-Path $bin 'start-mark.ps1')`""
$trigger = New-ScheduledTaskTrigger -AtLogOn -User $env:USERNAME
$settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries `
    -ExecutionTimeLimit ([TimeSpan]::Zero) -RestartCount 3 -RestartInterval (New-TimeSpan -Minutes 1)
Register-ScheduledTask -TaskName "Mark" -Action $action -Trigger $trigger -Settings $settings `
    -Description "Mark personal assistant (WhatsApp + Claude Code)" -Force | Out-Null
Write-Host "Installed $bin\mark.exe and registered the 'Mark' task (at logon)."

& (Join-Path $bin "start-mark.ps1")
