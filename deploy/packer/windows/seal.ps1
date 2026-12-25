# The last step of a Windows template's build (spec §12.7): the enrolment key,
# then Sysprep, which takes out what must not be the same in every igloo, and
# Packer's way in.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$state = 'C:\ProgramData\Iglu\state' # agentapi.WindowsState
$work = 'C:\iglu-build'

icacls.exe $state /inheritance:r /grant:r '*S-1-5-18:(OI)(CI)F' '*S-1-5-32-544:(OI)(CI)F' | Out-Null
if ($LASTEXITCODE) { throw 'the enrolment key could not be closed to others' }
Copy-Item "$work\enrol.key" $state # not moved, so that it gets this folder's rights
Set-Service -Name iglu-agent -StartupType Automatic
Set-Service -Name cloudbase-init -StartupType Automatic

# Packer is still connected, so its way in only stays shut from the next start:
# the service does not start, and the open port is not remembered.
Set-Service -Name WinRM -StartupType Disabled
New-NetFirewallRule -PolicyStore ActiveStore -DisplayName 'Iglu template build' -Direction Inbound -Protocol TCP -LocalPort 5986 -Action Allow | Out-Null
Remove-NetFirewallRule -PolicyStore PersistentStore -Name iglu-build

# Sysprep refuses an app that one account has and new ones would not get.
# https://learn.microsoft.com/en-us/troubleshoot/windows-client/setup-upgrade-and-drivers/sysprep-fails-remove-or-update-store-apps
$forAll = @(Get-AppxProvisionedPackage -Online).DisplayName
foreach ($app in Get-AppxPackage -AllUsers | Where-Object { -not $_.NonRemovable -and -not $_.IsFramework -and $forAll -notcontains $_.Name }) {
    try { Remove-AppxPackage -AllUsers -Package $app.PackageFullName } catch { Write-Warning "$($app.Name) stays: $_" }
}

dism.exe /Online /Cleanup-Image /StartComponentCleanup /ResetBase /Quiet
if ($LASTEXITCODE -notin 0, 3010) { Write-Warning "the old versions of updated files stay: $LASTEXITCODE" }
Remove-Item -Recurse -Force "$env:SystemRoot\SoftwareDistribution\Download\*" -ErrorAction SilentlyContinue
$winlogon = 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Winlogon'
Remove-ItemProperty $winlogon AutoAdminLogon, DefaultPassword, AutoLogonCount -ErrorAction SilentlyContinue

# Nobody learns this password: the agent replaces it when the igloo starts.
$bytes = New-Object byte[] 24
[Security.Cryptography.RandomNumberGenerator]::Create().GetBytes($bytes)
$answers = "$env:SystemRoot\System32\Sysprep\iglu-unattend.xml"
$from = "$((Get-Volume -FileSystemLabel IGLU).DriveLetter):\unattend.xml"
[IO.File]::WriteAllText($answers, (Get-Content -Raw $from).Replace('@PASSWORD@', 'aA1' + [Convert]::ToBase64String($bytes)))
Remove-Item -Recurse -Force $work

$p = Start-Process -FilePath "$env:SystemRoot\System32\Sysprep\sysprep.exe" -ArgumentList '/generalize', '/oobe', '/mode:vm', '/quiet', '/quit', "/unattend:$answers" -Wait -PassThru
Remove-Item -Force $answers
$is = (Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Setup\State').ImageState
if ($is -ne 'IMAGE_STATE_GENERALIZE_RESEAL_TO_OOBE') {
    Get-Content "$env:SystemRoot\System32\Sysprep\Panther\setuperr.log" -Tail 40 -ErrorAction SilentlyContinue
    throw "Sysprep ended with $($p.ExitCode) and left Windows as $is"
}
try { Optimize-Volume -DriveLetter C -ReTrim } catch { Write-Warning "the storage keeps the free space: $_" }
exit 0 # not what the last program ended with
