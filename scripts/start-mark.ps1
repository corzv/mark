# Starts Mark hidden in the background, logging to ~/.mark/mark.log.
# Used by the "Mark" scheduled task (at logon); safe to run by hand. Won't start twice.
$ErrorActionPreference = "Stop"
$home_ = Join-Path $HOME ".mark"
$exe = Join-Path $home_ "bin\mark.exe"
$log = Join-Path $home_ "mark.log"

$running = Get-Process mark -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq $exe }
if ($running) {
    Write-Host "Mark is already running (PID $($running.Id))."
    exit 0
}
if (Test-Path $log) {
    # keep the previous run's log
    Move-Item $log "$log.1" -Force
}
$p = Start-Process -FilePath $exe -WorkingDirectory $home_ -WindowStyle Hidden `
    -RedirectStandardOutput $log -RedirectStandardError "$log.err" -PassThru
Write-Host "Mark started (PID $($p.Id)). Log: $log"
