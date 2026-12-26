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
foreach ($turn in 1..3) {
    $w = Measure-Command {
        $log = Get-Service EventLog
        $others = @($log.DependentServices | Where-Object Status -eq Running)
        "depending: $(($log.DependentServices | ForEach-Object { "$($_.Name)=$($_.Status)" }) -join ' ')" | Out-Host
        foreach ($try in 1..5) {
            try { Stop-Service EventLog -Force -ErrorAction Stop -WarningAction SilentlyContinue; "stopped at try $try" | Out-Host; break } catch { "try ${try}: $_" | Out-Host; Start-Sleep 5 }
        }
        foreach ($f in Get-ChildItem $logs) { try { Remove-Item -LiteralPath $f.FullName -Force -ErrorAction Stop } catch { "$($f.Name) cannot go: $_" | Out-Host } }
        "files left $((Get-ChildItem $logs).Count), service $((Get-Service EventLog).Status)" | Out-Host
        Start-Service EventLog
        foreach ($o in $others) { try { Start-Service $o.Name -ErrorAction Stop } catch { "$($o.Name): $_" | Out-Host } }
    }
    "turn $turn took $($w.TotalSeconds)"
    if ($turn -eq 1) { Look 'after turn 1' }
    powershell.exe -NoProfile -NonInteractive -Command "`$x = 'hush-quick-4711'; whoami" | Out-Null
    Start-Sleep 20
}
wevtutil.exe cl 'Windows PowerShell'
Look 'after'
$after = Get-WinEvent -ListLog * -ErrorAction SilentlyContinue | ForEach-Object { "$($_.LogName) $($_.LogFilePath) $($_.IsEnabled) $($_.MaximumSizeInBytes) $($_.SecurityDescriptor)" }
"differences:"; Compare-Object $before $after | Select-Object -First 20 | Format-List | Out-String
powershell.exe -NoProfile -Command 'whoami' | Out-Null; Start-Sleep 3
Get-WinEvent -LogName 'Windows PowerShell' -MaxEvents 3 | ForEach-Object { "works: $($_.Id)" }
Get-WinEvent -LogName System -MaxEvents 3 | ForEach-Object { "works: $($_.Id) $($_.ProviderName)" }
