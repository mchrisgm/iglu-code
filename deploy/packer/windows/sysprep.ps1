# Runs Sysprep, which takes out what must not be the same in every igloo and has Windows
# start as a new igloo next: at the end of a template's build, by seal.ps1, and by the
# agent when the copy of an igloo becomes a team template (spec §12.16).
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'

# Sysprep refuses an app that one account has and new ones would not get.
# https://learn.microsoft.com/en-us/troubleshoot/windows-client/setup-upgrade-and-drivers/sysprep-fails-remove-or-update-store-apps
$forAll = @(Get-AppxProvisionedPackage -Online).DisplayName
foreach ($app in Get-AppxPackage -AllUsers | Where-Object { -not $_.NonRemovable -and -not $_.IsFramework -and $forAll -notcontains $_.Name }) {
    try { Remove-AppxPackage -AllUsers -Package $app.PackageFullName } catch { Write-Warning "$($app.Name) stays: $_" }
}

$winlogon = 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Winlogon'
Remove-ItemProperty $winlogon AutoAdminLogon, DefaultPassword, AutoLogonCount -ErrorAction SilentlyContinue

# Nobody learns this password: the agent replaces it when the igloo starts.
$bytes = New-Object byte[] 24
[Security.Cryptography.RandomNumberGenerator]::Create().GetBytes($bytes)
$answers = "$env:SystemRoot\System32\Sysprep\iglu-unattend.xml"
[IO.File]::WriteAllText($answers, (Get-Content -Raw 'C:\Program Files\Iglu\publish\unattend.xml').Replace('@PASSWORD@', 'aA1' + [Convert]::ToBase64String($bytes)))

$p = Start-Process -FilePath "$env:SystemRoot\System32\Sysprep\sysprep.exe" -ArgumentList '/generalize', '/oobe', '/mode:vm', '/quiet', '/quit', "/unattend:$answers" -Wait -PassThru
Remove-Item -Force $answers
$is = (Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Setup\State').ImageState
if ($is -ne 'IMAGE_STATE_GENERALIZE_RESEAL_TO_OOBE') {
    $why = (Get-Content "$env:SystemRoot\System32\Sysprep\Panther\setuperr.log" -Tail 10 -ErrorAction SilentlyContinue) -join "`n"
    throw "Sysprep ended with $($p.ExitCode) and left Windows as ${is}: $why"
}
