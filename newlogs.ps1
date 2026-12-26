trap { [Console]::Error.WriteLine("$_"); exit 1 }
$ErrorActionPreference = 'Stop'
$id = (Get-CimInstance Win32_Service -Filter "Name = 'EventLog'").ProcessId
if ($id) { Stop-Process -Force -Id $id; Wait-Process -Id $id -Timeout 30 -ErrorAction SilentlyContinue }
Remove-Item -Force "$env:SystemRoot\System32\winevt\Logs\*"
foreach ($try in 1..12) { try { Start-Service EventLog; break } catch { if ($try -eq 12) { throw }; Start-Sleep 5 } }
