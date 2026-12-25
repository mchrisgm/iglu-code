$ErrorActionPreference = 'Stop'
$dir = 'C:\iglu-test'; New-Item -ItemType Directory -Force $dir | Out-Null
Invoke-WebRequest https://live.sysinternals.com/handle64.exe -OutFile $dir\handle64.exe
$r = (Get-ChildItem 'C:\Program Files\R\R-*\bin\R.exe' -ErrorAction SilentlyContinue | Select-Object -Last 1).FullName
if (-not $r) {
    Invoke-WebRequest https://cloud.r-project.org/bin/windows/base/old/4.6.2/R-4.6.2-win.exe -OutFile $dir\r.exe
    Start-Process -Wait $dir\r.exe '/VERYSILENT /SUPPRESSMSGBOXES /NORESTART'
    $r = (Get-ChildItem 'C:\Program Files\R\R-*\bin\R.exe' | Select-Object -Last 1).FullName
}
"R is $r"
go test -c -o $dir\quick.exe ./internal/agent
if ($LASTEXITCODE) { exit 1 }
@"
@echo off
set QUICK_R=$r
cd /d $dir
start /b cmd /c "quick.exe -test.v -test.run TestQuickHive > hive.txt 2>&1 & echo done > hive.done"
quick.exe -test.v -test.timeout 25m -test.run TestQuickR > r.txt 2>&1
echo done > r.done
"@ | Set-Content -Encoding ascii "$dir\quick.cmd"
$action = New-ScheduledTaskAction -Execute 'cmd.exe' -Argument "/c $dir\quick.cmd"
Register-ScheduledTask -TaskName quick -Action $action -Principal (New-ScheduledTaskPrincipal -UserId 'S-1-5-18' -RunLevel Highest) -Force | Out-Null
Start-ScheduledTask -TaskName quick
for ($i = 0; $i -lt 800 -and -not ((Test-Path $dir\r.done) -and (Test-Path $dir\hive.done)); $i++) { Start-Sleep 2 }
Get-Content $dir\hive.txt; '======'; Get-Content $dir\r.txt
