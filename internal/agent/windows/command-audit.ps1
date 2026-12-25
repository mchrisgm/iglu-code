# Written by iglu-agent because command audit is on for this igloo.
# It sends each command typed in a terminal to the agent, which hides secrets
# in it and reports it to Iglu.
$given = [Environment]::GetCommandLineArgs()
$script = $given -match '^[-/](c|f|e$|ec|en|noni)' -and -not ($given -match '^[-/]noe')
if ($global:__iglu -or $script -or $Host.Name -ne 'ConsoleHost' -or [Console]::IsOutputRedirected) { return } # not a terminal
$where = if ([Diagnostics.Process]::GetCurrentProcess().SessionId) { 'desktop' } else { 'terminal' } # people may share a desktop
$global:__iglu = @{ Read = $function:PSConsoleHostReadLine; TTY = "$where $PID" }
function global:__iglu_send([bool]$ok) {
    Set-StrictMode -Off
    $it = $global:__iglu
    if (-not $it.Line) { return }
    # LASTEXITCODE is of the last program, maybe some lines ago, unless this line failed without an error of PowerShell itself.
    $cmdlet = $global:Error.Count -and -not [object]::ReferenceEquals($global:Error[0], $it.Error) -and $global:Error[0].FullyQualifiedErrorId -notmatch '^(NativeCommandError|ProgramExitedWithNonZeroCode)'
    $code = if ($ok) { 0 } elseif (-not $cmdlet -and $global:LASTEXITCODE -ge 1 -and $global:LASTEXITCODE -le 255) { $global:LASTEXITCODE } else { 1 }
    $dir, $line = ($it.Dir, $it.Line.Substring(0, [Math]::Min(16000, $it.Line.Length))).ForEach({ $_.Replace('\', '\\').Replace("`t", '\t').Replace("`r", '').Replace("`n", '\n') })
    $it.Line = $null
    try {
        $to = New-Object System.IO.Pipes.NamedPipeClientStream '.', 'iglu-commands', 'Out'
        $to.Connect(500)
        $bytes = [Text.Encoding]::UTF8.GetBytes(" iglu-command: $($it.At)`t$code`t$($it.TTY)`t$dir`t$line")
        $to.Write($bytes, 0, $bytes.Length)
        $to.Dispose()
    } catch { } # the agent restarts
}
# PowerShell calls this for each line, and so when the one before it is done.
function global:PSConsoleHostReadLine {
    __iglu_send $?
    Set-StrictMode -Off
    $line = if ($global:__iglu.Read) { & $global:__iglu.Read } else { $Host.UI.ReadLine() }
    if ("$line".Trim()) {
        $global:__iglu.Line = "$line"
        $global:__iglu.Error = if ($global:Error.Count) { $global:Error[0] }
        $global:__iglu.At = [DateTimeOffset]::UtcNow.ToUnixTimeSeconds()
        $global:__iglu.Dir = "$($ExecutionContext.SessionState.Path.CurrentLocation.ProviderPath)"
    }
    $line
}
# A line that ends the shell is not followed by another.
$null = Register-EngineEvent -SourceIdentifier PowerShell.Exiting -SupportEvent -Action { __iglu_send $true }
'Commands typed in this terminal are recorded.'
