$ErrorActionPreference = 'Stop'
New-Item -ItemType Directory -Force C:\lab, C:\labuser | Out-Null
$pw = 'Lab-' + [guid]::NewGuid()
New-LocalUser labber -Password (ConvertTo-SecureString $pw -AsPlainText -Force) | Out-Null; Add-LocalGroupMember -SID S-1-5-32-545 -Member labber
icacls C:\labuser /grant 'labber:(OI)(CI)F' | Out-Null
Copy-Item lab\*.ps1 C:\labuser
icacls C:\labuser\*.ps1 /grant 'labber:R' | Out-Null
function Run([string]$name, [string]$script, $who, [string]$password) {
  "@echo off`r`npwsh -NoProfile -ExecutionPolicy Bypass -File C:\labuser\$script > C:\labuser\$name.txt 2>&1`r`necho %errorlevel% > C:\labuser\$name.code" | Set-Content -Encoding ascii "C:\labuser\$name.cmd"
  $action = New-ScheduledTaskAction -Execute cmd.exe -Argument "/c C:\labuser\$name.cmd"
  if ($password) { Register-ScheduledTask -TaskName $name -Action $action -User $who -Password $password -Force | Out-Null }
  else { Register-ScheduledTask -TaskName $name -Action $action -Principal (New-ScheduledTaskPrincipal -UserId $who -RunLevel Highest) -Force | Out-Null }
  Start-ScheduledTask $name
  $end = (Get-Date).AddMinutes(18)
  while (-not (Test-Path "C:\labuser\$name.code") -and (Get-Date) -lt $end) { Start-Sleep 2 }
  "::group::$name"; Get-Content "C:\labuser\$name.txt"; '::endgroup::'
}
$rights = Join-Path $env:TEMP rights.inf
secedit /export /cfg $rights /areas USER_RIGHTS | Out-Null
$sid = (New-Object Security.Principal.NTAccount labber).Translate([Security.Principal.SecurityIdentifier]).Value
(Get-Content $rights) -replace '^(SeBatchLogonRight = .*)$', "`$1,*$sid" | Set-Content -Encoding unicode $rights
secedit /configure /db "$env:TEMP\r.sdb" /cfg $rights /areas USER_RIGHTS | Out-Null
Run system runtimes.ps1 'S-1-5-18' ''
Run user runtimes-user.ps1 labber $pw
