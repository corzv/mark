# Supervisor for Mark: starts it hidden and restarts it whenever it exits, with
# backoff. Run by the "Mark" scheduled task at logon; only one supervisor runs at a time.
# To stop Mark on purpose use stop-mark.ps1 (it leaves a stop flag first).
$ErrorActionPreference = "Stop"
$dir = Join-Path $HOME ".mark"
$exe = Join-Path $dir "bin\mark.exe"
$log = Join-Path $dir "mark.log"
$stopFlag = Join-Path $dir "stop"
$restartFlag = Join-Path $dir "restart" # Mark, or its updater, wants it started now
$supLog = Join-Path $dir "supervisor.log"

$mutex = New-Object System.Threading.Mutex($false, "Local\MarkSupervisor")
if (-not $mutex.WaitOne(0)) {
    Write-Host "Mark supervisor is already running."
    exit 0
}
Remove-Item $stopFlag, $restartFlag -ErrorAction SilentlyContinue

# Open Mark's window once per logon. markw.exe has no console, so no terminal opens.
if ($env:MARK_NO_CONSOLE -ne "1") {
    Start-Process -FilePath (Join-Path $dir "bin\markw.exe") -WorkingDirectory $dir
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
        $until = (Get-Date).AddSeconds($delay)
        while ((Get-Date) -lt $until -and -not (Test-Path $restartFlag) -and -not (Test-Path $stopFlag)) { Start-Sleep -Milliseconds 200 }
        if (Test-Path $stopFlag) { # the window closed meanwhile
            Add-Content $supLog "$(Get-Date -Format s) stopped on request"
            break
        }
        if (Test-Path $restartFlag) { Remove-Item $restartFlag -ErrorAction SilentlyContinue; $delay = 5 }
        else { $delay = [Math]::Min($delay * 2, 300) }
    }
}
finally {
    $mutex.ReleaseMutex()
}
