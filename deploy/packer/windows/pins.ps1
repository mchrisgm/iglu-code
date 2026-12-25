# Says in a terminal, once for each repository, that Iglu has it use another version
# than the one it pins (spec §12.22), as pinWarning in internal/agent/runtimes.go does
# in a Linux igloo. setup.ps1 has PowerShell read this.
if ($global:__iglu_pins -or $Host.Name -ne 'ConsoleHost') { return }
$global:__iglu_pins = @{ Read = $function:PSConsoleHostReadLine; Told = @() }
# PowerShell calls this for each line that somebody types.
function global:PSConsoleHostReadLine {
    Set-StrictMode -Off
    $it = $global:__iglu_pins
    for ($dir = $ExecutionContext.SessionState.Path.CurrentFileSystemLocation.ProviderPath; $dir; $dir = [IO.Path]::GetDirectoryName($dir)) {
        $file = [IO.Path]::Combine($dir, '.mise.local.toml')
        if (-not [IO.File]::Exists($file)) { continue }
        if ($it.Told -notcontains $dir) {
            $it.Told += $dir
            $lines = try { [IO.File]::ReadAllLines($file) } catch { '' }
            if ("$(@($lines)[0])".StartsWith('# Written by Iglu')) {
                @($lines) -match '^# .* is pinned; .* is used\.$' | ForEach-Object { [Console]::Error.WriteLine("Iglu: $($_.Substring(2))") }
                [Console]::Error.WriteLine("Iglu: your firm's policy does not allow the pinned version. To ask for it, request access to Language versions in the igloo's Edit settings.")
            }
        }
        break
    }
    if ($it.Read) { & $it.Read } else { $Host.UI.ReadLine() }
}
