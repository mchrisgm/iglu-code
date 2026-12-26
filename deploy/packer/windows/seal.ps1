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

dism.exe /Online /Cleanup-Image /StartComponentCleanup /ResetBase /Quiet
if ($LASTEXITCODE -notin 0, 3010) { Write-Warning "the old versions of updated files stay: $LASTEXITCODE" }
Remove-Item -Recurse -Force "$env:SystemRoot\SoftwareDistribution\Download\*" -ErrorAction SilentlyContinue
Remove-Item -Recurse -Force $work

& 'C:\Program Files\Iglu\publish\sysprep.ps1'
try { Optimize-Volume -DriveLetter C -ReTrim } catch { Write-Warning "the storage keeps the free space: $_" }
exit 0 # not what the last program ended with
