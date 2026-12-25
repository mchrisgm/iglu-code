# Lists what is installed in this Windows (spec §12.7): for the manifest of a template, by
# scan.ps1, and by the agent for that of a team template (spec §12.16).
$ErrorActionPreference = 'Stop'
$windows = Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion'
$installed = @(@{ name = (Get-CimInstance Win32_OperatingSystem).Caption; version = "10.0.$($windows.CurrentBuild).$($windows.UBR)" })
foreach ($key in 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\*', 'HKLM:\SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\*') {
    $installed += @(Get-ItemProperty $key -ErrorAction SilentlyContinue | Where-Object { $_.DisplayName -and $_.DisplayVersion } |
        ForEach-Object { @{ name = $_.DisplayName; version = [string]$_.DisplayVersion } })
}
$pip = @()
$python = Get-ChildItem 'C:\Program Files\Python3*\python.exe' | Select-Object -Last 1
if ($python) {
    $pip = @(& $python.FullName -m pip list --format json --disable-pip-version-check | ConvertFrom-Json | ForEach-Object { $_ })
    if ($LASTEXITCODE) { throw 'Python does not work' }
}
@{ programs = $installed; pip = $pip }
