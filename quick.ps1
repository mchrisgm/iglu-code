(Get-Content -Raw inner.ps1).Replace('VARIANT', $env:VARIANT) | Set-Content inner.ps1
$here = $PWD.Path
Register-ScheduledTask quick -Force -User SYSTEM -RunLevel Highest -Settings (New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries) -Action (New-ScheduledTaskAction -Execute cmd.exe -Argument "/c powershell.exe -NoProfile -ExecutionPolicy Bypass -File $here\inner.ps1 > $here\out.txt 2>&1") | Out-Null
Start-ScheduledTask quick; Start-Sleep 5
while ((Get-ScheduledTask quick).State -eq 'Running') { Start-Sleep 3 }
Get-Content out.txt
exit 0
