# Which program keeps the folders of PATH from being moved: is it VS Code, with the extensions of the template?
$ErrorActionPreference = 'Stop'; $ProgressPreference = 'SilentlyContinue'
Invoke-WebRequest 'https://vscode.download.prss.microsoft.com/dbazure/download/stable/5333c1dd678257d8b3d71cbd683e0923ad2d3d0d/VSCodeSetup-x64-1.151.1.exe' -OutFile "$env:RUNNER_TEMP\vscode.exe"
Start-Process -Wait "$env:RUNNER_TEMP\vscode.exe" '/VERYSILENT /NORESTART /MERGETASKS=!runcode'
Invoke-WebRequest https://live.sysinternals.com/handle64.exe -OutFile "$env:RUNNER_TEMP\handle64.exe"
$code = 'C:\Program Files\Microsoft VS Code'
foreach ($e in 'ms-python.python', 'ms-python.debugpy', 'ms-toolsai.jupyter', 'charliermarsh.ruff', 'esbenp.prettier-vscode') { & "$code\bin\code.cmd" --install-extension $e 2>&1 | Select-Object -Last 1 }
$dirs = 'C:\ghcup', 'C:\mingw64', 'C:\npm', 'C:\Strawberry', 'C:\Program Files (x86)\Windows Kits', 'C:\ProgramData\chocolatey', 'C:\vcpkg', 'C:\Program Files\dotnet'
function Try-Move($when) {
    $no = foreach ($d in $dirs) { try { [IO.Directory]::Move($d, "$d-aside"); [IO.Directory]::Move("$d-aside", $d) } catch { $d } }
    "$when : refused $(@($no).Count): $($no -join ', ')"
}
Try-Move 'before'
Start-Process "$code\Code.exe" '--disable-gpu'
$n = 0
foreach ($i in 1..20) {
    Start-Sleep 15
    $line = Try-Move "$($i * 15) s"; $line
    if ($line -notmatch 'refused 0') { $n++; if ($n -eq 1) { & "$env:RUNNER_TEMP\handle64.exe" -accepteula -nobanner C:\ghcup; & "$env:RUNNER_TEMP\handle64.exe" -accepteula -nobanner C:\Strawberry } }
    if ($n -ge 3) { break }
}
Get-Process Code -ErrorAction SilentlyContinue | Group-Object Name | ForEach-Object { "$($_.Name) $($_.Count)" }
taskkill /F /T /IM Code.exe | Select-Object -Last 1
foreach ($i in 1..4) { Try-Move "stopped, $i"; Start-Sleep 2 }
