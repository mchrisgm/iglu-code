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
Cleanup 'untouched'
"--- a full disk alone"
Full 20
Cleanup 'after a full disk'
"--- as it is now: new files, service started, full disk"
FreshLogs; Start-Service EventLog -ErrorAction SilentlyContinue
"service $((Get-Service EventLog).Status), $((Get-ChildItem $logs).Count) files"
Full 90
"service $((Get-Service EventLog).Status), $((Get-ChildItem $logs).Count) files"
Cleanup 'new files, then a full disk'
Start-Sleep 30
Cleanup 'half a minute later'
"--- the service off while the disk is full"
Set-Service EventLog -StartupType Disabled; "disabled $?"
FreshLogs
Full 90
"service $((Get-Service EventLog).Status), $((Get-ChildItem $logs).Count) files"
Set-Service EventLog -StartupType Automatic; "automatic $?"
Start-Service EventLog; "started $?, $((Get-Service EventLog).Status)"
Cleanup 'service off while full'
"start type $((Get-CimInstance Win32_Service -Filter "Name = 'EventLog'").StartMode)"
"--- and once more"
Set-Service EventLog -StartupType Disabled; FreshLogs; Full 5; Set-Service EventLog -StartupType Automatic; Start-Service EventLog
Cleanup 'once more'
Get-WinEvent -LogName System -MaxEvents 3 | ForEach-Object { "works: $($_.Id) $($_.ProviderName)" }
