$logs = "$env:SystemRoot\System32\winevt\Logs"
function Look([string]$when) {
    "== $when"
    foreach ($f in Get-ChildItem $logs) {
        try {
            $s = [IO.File]::Open($f.FullName, 'Open', 'Read', 'ReadWrite, Delete')
            $b = New-Object byte[] $s.Length; $n = 0
            while ($n -lt $b.Length -and ($r = $s.Read($b, $n, $b.Length - $n))) { $n += $r }
            $s.Close()
            $t = [Text.Encoding]::Unicode.GetString($b); $odd = [Text.Encoding]::Unicode.GetString($b, 1, $b.Length - 1)
            $c = ([regex]::Matches($t, 'hush-quick-4711')).Count + ([regex]::Matches($odd, 'hush-quick-4711')).Count
            if ($c) { "$($f.Name): $c of $($b.Length) bytes" }
        } catch { "$($f.Name): $_" }
    }
    "$((Get-ChildItem $logs).Count) files, $((Get-ChildItem $logs | Measure-Object Length -Sum).Sum) bytes, others than evtx: $((Get-ChildItem $logs | Where-Object Extension -ne .evtx).Name -join ' ')"
}
"$(whoami) $((Get-CimInstance Win32_OperatingSystem).Version)"
Write-EventLog -LogName Application -Source 'Application Error' -EventId 1000 -Message 'hush-quick-4711'
1..12 | ForEach-Object { powershell.exe -NoProfile -NonInteractive -Command "`$x = 'hush-quick-4711'; whoami" | Out-Null }
Start-Sleep 5
wevtutil.exe cl 'Windows PowerShell'; wevtutil.exe cl Application
Look 'before'
$before = Get-WinEvent -ListLog * -ErrorAction SilentlyContinue | ForEach-Object { "$($_.LogName) $($_.LogFilePath) $($_.IsEnabled) $($_.MaximumSizeInBytes) $($_.SecurityDescriptor)" }
try { ([IO.File]::Open("$logs\Windows PowerShell.evtx", 'Open', 'ReadWrite', 'ReadWrite, Delete')).Close(); 'can be written' } catch { "cannot be written: $_" }
"failure actions: $((sc.exe qfailure EventLog) -join ' ')"
foreach ($turn in 1..3) {
    $w = Measure-Command {
        $id = (Get-CimInstance Win32_Service -Filter "Name = 'EventLog'").ProcessId
        "in the same process: $((Get-CimInstance Win32_Service -Filter "ProcessId = $id").Name -join ' ')" | Out-Host
        try { Stop-Process -Id $id -Force -ErrorAction Stop } catch { "not ended: $_" | Out-Host }
        Wait-Process -Id $id -Timeout 20 -ErrorAction SilentlyContinue
        "service $((Get-Service EventLog).Status)" | Out-Host
        foreach ($f in Get-ChildItem $logs) { try { Remove-Item -LiteralPath $f.FullName -Force -ErrorAction Stop } catch { "$($f.Name) cannot go: $_" | Out-Host; break } }
        "files left $((Get-ChildItem $logs).Count), service $((Get-Service EventLog).Status)" | Out-Host
        Start-Service EventLog
        "depending: $(((Get-Service EventLog).DependentServices | ForEach-Object { "$($_.Name)=$($_.Status)" }) -join ' ')" | Out-Host
    }
    "turn $turn took $($w.TotalSeconds)"
    if ($turn -eq 1) { Look 'after turn 1' }
    powershell.exe -NoProfile -NonInteractive -Command "`$x = 'hush-quick-4711'; whoami" | Out-Null
    Start-Sleep 20
}
Get-Process -Id (Get-CimInstance Win32_Service -Filter "Name = 'EventLog'").ProcessId | ForEach-Object { "now $($_.Name) $($_.Id)" }
wevtutil.exe cl 'Windows PowerShell'
Look 'after'
$after = Get-WinEvent -ListLog * -ErrorAction SilentlyContinue | ForEach-Object { "$($_.LogName) $($_.LogFilePath) $($_.IsEnabled) $($_.MaximumSizeInBytes) $($_.SecurityDescriptor)" }
"differences:"; Compare-Object $before $after | Select-Object -First 20 | Format-List | Out-String
powershell.exe -NoProfile -Command 'whoami' | Out-Null; Start-Sleep 3
Get-WinEvent -LogName 'Windows PowerShell' -MaxEvents 3 | ForEach-Object { "works: $($_.Id)" }
Get-WinEvent -LogName System -MaxEvents 3 | ForEach-Object { "works: $($_.Id) $($_.ProviderName)" }
