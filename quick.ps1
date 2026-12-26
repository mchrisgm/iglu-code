$logs = "$env:SystemRoot\System32\winevt\Logs"
function Look([string]$when) {
    "== $when"
    foreach ($f in Get-ChildItem $logs -Filter *.evtx) {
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
}
Get-CimInstance Win32_OperatingSystem | ForEach-Object { "$($_.Caption) $($_.Version)" }
"generalize:"; Select-String -Path C:\Windows\System32\Sysprep\ActionFiles\Generalize.xml -Pattern 'event|wevt|wmi' | ForEach-Object { $_.Line.Trim() }
wevtutil.exe gl 'Windows PowerShell'
1..3 | ForEach-Object { powershell.exe -NoProfile -NonInteractive -Command "`$x = 'hush-quick-4711'; whoami" }
cmd.exe /c "echo hush-quick-4711"
Start-Sleep 5
Look 'after the commands'
wevtutil.exe cl 'Windows PowerShell'; "cleared $LASTEXITCODE"
Start-Sleep 5
Look 'after clearing'
1..12 | ForEach-Object { powershell.exe -NoProfile -NonInteractive -Command "`$x = 'hush-quick-4711'; whoami" | Out-Null }
Start-Sleep 5
Look 'after more commands'
$all = @(wevtutil.exe el)
"$($all.Count) logs, with something in them: $(@(Get-WinEvent -ListLog * -ErrorAction SilentlyContinue | Where-Object RecordCount).Count)"
$w = Measure-Command { Get-WinEvent -ListLog * -ErrorAction SilentlyContinue | Where-Object RecordCount | ForEach-Object { wevtutil.exe cl $_.LogName 2>&1 | ForEach-Object { "$_" } } | Out-Host }
"cleared in $($w.TotalSeconds)"
Start-Sleep 5
Look 'after clearing all'
"files: $((Get-ChildItem $logs | Measure-Object Length -Sum).Sum)"
"stopping"
try { Stop-Service EventLog -Force -ErrorAction Stop; Get-Service EventLog | ForEach-Object { "$($_.Status)" } } catch { "not stopped: $_" }
Remove-Item "$logs\Windows PowerShell.evtx" -ErrorAction SilentlyContinue; "gone: $(-not (Test-Path "$logs\Windows PowerShell.evtx"))"
Start-Service EventLog -ErrorAction SilentlyContinue; Start-Sleep 3
Look 'at the end'
exit 0
