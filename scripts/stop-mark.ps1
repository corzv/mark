# Stops Mark on purpose (the supervisor won't restart it). Its terminals live in
# a process of their own and wait for it half an hour. Start again with:
#   Start-ScheduledTask -TaskName Mark
$dir = Join-Path $HOME ".mark"
New-Item -ItemType File -Force (Join-Path $dir "stop") | Out-Null
Get-Process mark, markw -ErrorAction SilentlyContinue |
    Where-Object { $_.Path -like (Join-Path $dir "bin\*") } |
    Stop-Process -Force
# Wait for the supervisor to notice and exit.
$m = New-Object System.Threading.Mutex($false, "Local\MarkSupervisor")
if ($m.WaitOne(15000)) { $m.ReleaseMutex(); Write-Host "Mark stopped." }
else { Write-Host "Mark stopped; the supervisor is still exiting." }

# whisper-server dies with Mark (job object); this covers older builds.
Get-Process whisper-server -ErrorAction SilentlyContinue | Where-Object { $_.Path -like (Join-Path $dir 'tools\*') } | Stop-Process -Force
