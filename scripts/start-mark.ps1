# Supervisor for Mark: starts it hidden and restarts it whenever it exits, with
# backoff. Run by the "Mark" scheduled task at logon; only one supervisor runs at a time.
# To stop Mark on purpose use stop-mark.ps1 (it leaves a stop flag first).
$ErrorActionPreference = "Stop"
$dir = Join-Path $HOME ".mark"
$exe = Join-Path $dir "bin\mark.exe"
$log = Join-Path $dir "mark.log"
$stopFlag = Join-Path $dir "stop"
$supLog = Join-Path $dir "supervisor.log"

$mutex = New-Object System.Threading.Mutex($false, "Local\MarkSupervisor")
if (-not $mutex.WaitOne(0)) {
    Write-Host "Mark supervisor is already running."
    exit 0
}
Remove-Item $stopFlag -ErrorAction SilentlyContinue

# Open Mark's window once per logon. Closing it doesn't stop Mark. Its console is
# hidden: the window itself is a WebView2 window that shows on its own.
if ($env:MARK_NO_CONSOLE -ne "1") {
    Start-Process -FilePath $exe -ArgumentList "console" -WorkingDirectory $dir -WindowStyle Hidden
}

$delay = 5
try {
    while ($true) {
        if (Test-Path $log) { Move-Item $log "$log.1" -Force }
        $started = Get-Date
        $p = Start-Process -FilePath $exe -WorkingDirectory $dir -WindowStyle Hidden `
            -RedirectStandardOutput $log -RedirectStandardError "$log.err" -PassThru
        $null = $p.Handle # keep the handle so ExitCode is available
        Add-Content $supLog "$(Get-Date -Format s) started mark (PID $($p.Id))"
        $p.WaitForExit()
        if (Test-Path $stopFlag) {
            Add-Content $supLog "$(Get-Date -Format s) stopped on request"
            break
        }
        if (((Get-Date) - $started).TotalMinutes -gt 10) { $delay = 5 } # it ran fine for a while
        Add-Content $supLog "$(Get-Date -Format s) mark exited (code $($p.ExitCode)); restarting in $delay s"
        Start-Sleep -Seconds $delay
        $delay = [Math]::Min($delay * 2, 300)
    }
}
finally {
    $mutex.ReleaseMutex()
}
