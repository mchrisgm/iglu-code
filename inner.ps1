$logs = "$env:SystemRoot\System32\winevt\Logs"
Add-Type -TypeDefinition 'using System; using System.Runtime.InteropServices; public static class E { [DllImport("wevtapi.dll")] public static extern uint EvtIntSysprepCleanup(); }'
function Cleanup([string]$when) {
    $r = try { '0x{0:x}' -f [E]::EvtIntSysprepCleanup() } catch { "$_" }
    "SYSPREP $when -> $r"
}
function FreshLogs {
    $id = (Get-CimInstance Win32_Service -Filter "Name = 'EventLog'").ProcessId
    if ($id) { Stop-Process -Force -Id $id -ErrorAction Stop; Wait-Process -Id $id -Timeout 30 -ErrorAction SilentlyContinue }
    Remove-Item -Force "$logs\*" -ErrorAction Stop
}
function Full([int]$seconds) {
    # Takes the whole free space without writing it, and leaves it full for a while.
    $free = (Get-Volume -DriveLetter C).SizeRemaining
    $f = [IO.File]::Create('C:\quick-filler'); $f.SetLength($free - 20MB)
    $n = 20; while ($n -gt 0) { try { $f.SetLength($f.Length + 1MB) } catch { $n = 0 }; $n-- }
    $small = New-Object byte[] 4096; $g = [IO.File]::Create('C:\quick-filler2'); try { while ($true) { $g.Write($small, 0, 4096); $g.Flush($true) } } catch { }
    "FULL with $((Get-Volume -DriveLetter C).SizeRemaining) bytes free"
    1..5 | ForEach-Object { powershell.exe -NoProfile -Command 'whoami' | Out-Null }
    Start-Sleep $seconds
    $f.Close(); try { $g.Close() } catch { }; Remove-Item C:\quick-filler, C:\quick-filler2 -Force
    "again $((Get-Volume -DriveLetter C).SizeRemaining) bytes free"
}
"$(whoami) $((Get-CimInstance Win32_OperatingSystem).Version)"
function New-Logs([string]$when) {
    $t = Get-Date
    $said = powershell.exe -NoProfile -ExecutionPolicy Bypass -File "$PSScriptRoot\newlogs.ps1" 2>&1 | Out-String
    $s = Get-CimInstance Win32_Service -Filter "Name = 'EventLog'"
    "NEW $when exit $LASTEXITCODE in $([int]((Get-Date) - $t).TotalSeconds) s: $($s.State) $($s.ExitCode) $($said.Trim())"
}
foreach ($round in 1..8) {
    "--- round $round"
    New-Logs 'before'
    Full (10 * $round)
    Cleanup 'after the full disk'
    New-Logs 'after'
    Cleanup 'IN THE END'
}
"sessions: $((logman.exe query -ets | Select-String EventLog) -join '; ')"
