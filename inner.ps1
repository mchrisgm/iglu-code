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
$tag = "$env:SystemRoot\System32\Sysprep\Sysprep_succeeded.tag"
$panther = "$env:SystemRoot\System32\Sysprep\Panther"
function Sysprep([string]$when) {
    "--- sysprep $when; tag before: $(Test-Path $tag)"
    $from = @(Get-Content "$panther\setuperr.log" -ErrorAction SilentlyContinue).Count
    $act = @(Get-Content "$panther\setupact.log" -ErrorAction SilentlyContinue).Count
    $p = Start-Process -FilePath "$env:SystemRoot\System32\Sysprep\sysprep.exe" -ArgumentList '/generalize', '/oobe', '/mode:vm', '/quiet', '/quit' -PassThru
    $null = $p.Handle
    if (-not $p.WaitForExit(600000)) { 'still running after 10 minutes'; $p.Kill() }
    "exit code: $($p.ExitCode); tag: $(Test-Path $tag); state: $((Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Setup\State').ImageState)"
    Get-Content "$panther\setuperr.log" -ErrorAction SilentlyContinue | Select-Object -Skip $from | Select-Object -Last 12
    '... and the last lines of setupact.log'
    Get-Content "$panther\setupact.log" -ErrorAction SilentlyContinue | Select-Object -Skip $act | Select-Object -Last 8
}
"state: $((Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Setup\State').ImageState)"
$forAll = @(Get-AppxProvisionedPackage -Online).DisplayName
foreach ($app in Get-AppxPackage -AllUsers | Where-Object { -not $_.NonRemovable -and -not $_.IsFramework -and $forAll -notcontains $_.Name }) {
    try { Remove-AppxPackage -AllUsers -Package $app.PackageFullName } catch { "$($app.Name) stays: $_" }
}
FreshLogs; Start-Service EventLog -ErrorAction SilentlyContinue
Full 60
Cleanup 'broken on purpose'
Sysprep 'with the broken service'
Set-Service EventLog -StartupType Disabled; FreshLogs; Full 5; Set-Service EventLog -StartupType Automatic; Start-Service EventLog
Cleanup 'repaired'
Sysprep 'with the service repaired'
