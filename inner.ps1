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
"$(whoami) $((Get-CimInstance Win32_OperatingSystem).Version) variant VARIANT"
function Up([string]$when) {
    foreach ($wait in 0, 5, 15, 30, 60) {
        Start-Sleep $wait
        $why = ''; try { Start-Service EventLog -ErrorAction Stop } catch { $why = "$_ / $($_.Exception.InnerException.Message) / $($_.Exception.InnerException.InnerException.Message)" }
        $s = Get-CimInstance Win32_Service -Filter "Name = 'EventLog'"
        "START $when after $wait s: $($s.State) $($s.StartMode) exit $($s.ExitCode)/$($s.ServiceSpecificExitCode), process $($s.ProcessId), $((Get-ChildItem $logs).Count) files $why"
        if ($s.State -eq 'Running') { break }
    }
}
function Off { Set-Service EventLog -StartupType Disabled }
function On { Set-Service EventLog -StartupType Automatic }
switch ('VARIANT') {
    'off-5s' { Off; FreshLogs; Start-Sleep 5; On; Up 'off for 5 s' }
    'off-full' { Off; FreshLogs; Full 60; On; Up 'off while full' }
    'off-90s' { Off; FreshLogs; Start-Sleep 90; On; Up 'off for 90 s' }
    'kill-5s' { FreshLogs; Start-Sleep 5; Up '5 s after its end' }
    'twice' { FreshLogs; Up 'at once'; Full 60; Cleanup 'after the full disk'; FreshLogs; Up 'at once, again' }
    'twice-keep' { FreshLogs; Up 'at once'; Full 60; Cleanup 'after the full disk'; $id = (Get-CimInstance Win32_Service -Filter "Name = 'EventLog'").ProcessId; Stop-Process -Force -Id $id; Wait-Process -Id $id -Timeout 30 -ErrorAction SilentlyContinue; Up 'again, with its files' }
}
Cleanup 'at the end'
"sessions: $((logman.exe query -ets | Select-String EventLog) -join '; ')"
Get-ChildItem "$env:SystemRoot\System32\LogFiles\WMI\RtBackup" -ErrorAction SilentlyContinue | ForEach-Object { "RtBackup $($_.Name) $($_.Length)" }
Get-WinEvent -LogName System -MaxEvents 4 -ErrorAction SilentlyContinue | ForEach-Object { "works: $($_.Id) $($_.ProviderName)" }
