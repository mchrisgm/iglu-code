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
$w = Measure-Command {
    $n = 0
    $moved = foreach ($log in Get-WinEvent -ListLog * -ErrorAction SilentlyContinue) {
        $at = [Environment]::ExpandEnvironmentVariables($log.LogFilePath)
        if (-not (Test-Path -LiteralPath $at)) { continue }
        $was = $log.LogFilePath
        $log.LogFilePath = "%SystemRoot%\System32\winevt\Logs\iglu-$n.evtx"; $n++
        try { $log.SaveChanges() } catch { Write-Output "$($log.LogName) stays: $_" | Out-Host; continue }
        [pscustomobject]@{ Log = $log; Was = $was }
    }
    "$n logs, $(@($moved).Count) moved" | Out-Host
    foreach ($f in Get-ChildItem $logs -Exclude iglu-*) { try { Remove-Item -LiteralPath $f.FullName -Force -ErrorAction Stop } catch { "$($f.Name) cannot go: $_" | Out-Host } }
    foreach ($m in $moved) { $m.Log.LogFilePath = $m.Was; try { $m.Log.SaveChanges() } catch { "$($m.Log.LogName) does not go back: $_" | Out-Host } }
    foreach ($f in Get-ChildItem $logs -Filter iglu-*) { try { Remove-Item -LiteralPath $f.FullName -Force -ErrorAction Stop } catch { "$($f.Name) cannot go: $_" | Out-Host } }
}
"took $($w.TotalSeconds)"
Look 'after'
$after = Get-WinEvent -ListLog * -ErrorAction SilentlyContinue | ForEach-Object { "$($_.LogName) $($_.LogFilePath) $($_.IsEnabled) $($_.MaximumSizeInBytes) $($_.SecurityDescriptor)" }
"differences:"; Compare-Object $before $after | Select-Object -First 20 | Format-List | Out-String
powershell.exe -NoProfile -Command 'whoami' | Out-Null; Start-Sleep 3
Get-WinEvent -LogName 'Windows PowerShell' -MaxEvents 3 | ForEach-Object { "works: $($_.Id)" }
Get-WinEvent -LogName System -MaxEvents 3 | ForEach-Object { "works: $($_.Id) $($_.ProviderName)" }
