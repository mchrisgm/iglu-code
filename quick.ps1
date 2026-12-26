# Does something on the machine itself keep the folders of PATH from being moved?
$ErrorActionPreference = 'Stop'; $ProgressPreference = 'SilentlyContinue'
Invoke-WebRequest https://live.sysinternals.com/handle64.exe -OutFile C:\handle64.exe
$dirs = 'C:\ghcup', 'C:\hostedtoolcache', 'C:\mingw64', 'C:\npm', 'C:\Strawberry', 'C:\Program Files (x86)\Windows Kits', 'C:\ProgramData\chocolatey', 'C:\vcpkg'
$seen = $false
foreach ($i in 0..18) {
    $no = foreach ($d in $dirs) { try { [IO.Directory]::Move($d, "$d-aside"); [IO.Directory]::Move("$d-aside", $d) } catch { $d } }
    "$($i * 20) s : refused $(@($no).Count): $($no -join ', ')"
    if ($no -and -not $seen) {
        $seen = $true
        C:\handle64.exe -accepteula -nobanner C:\ghcup
        C:\handle64.exe -accepteula -nobanner C:\Strawberry
        Get-CimInstance Win32_Process | ForEach-Object { "$($_.ProcessId) $($_.ParentProcessId) $($_.Name) $($_.CommandLine)" }
    }
    Start-Sleep 20
}
