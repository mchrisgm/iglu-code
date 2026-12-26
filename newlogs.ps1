trap { [Console]::Error.WriteLine("$_"); exit 1 }
$ErrorActionPreference = 'Stop'
foreach ($try in 1..12) {
    try {
        $id = (Get-CimInstance Win32_Service -Filter "Name = 'EventLog'").ProcessId
        if ($id) { Stop-Process -Force -Id $id; Wait-Process -Id $id -Timeout 30 -ErrorAction SilentlyContinue }
        Remove-Item -Force "$env:SystemRoot\System32\winevt\Logs\*"
        Start-Service EventLog
        break
    } catch { if ($try -eq 12) { throw }; Start-Sleep 5 }
}
