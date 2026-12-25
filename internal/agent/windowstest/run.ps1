# Runs the test as LocalSystem, like the agent's service, and signs in to the
# desktop when the test asks for it (.github/workflows/windows.yml). Only for a
# machine that is thrown away.
$ErrorActionPreference = 'Stop'
$dir = 'C:\iglu-test'
New-Item -ItemType Directory -Force $dir | Out-Null

# A new Windows has no Python. GitHub's may have the one that the template
# installs, and Python's installer cannot take that over as LocalSystem, nor
# remove it. So Windows is made to forget it.
$products = 'HKLM:\SOFTWARE\Classes\Installer\Products'
Get-ChildItem $products | Where-Object { $_.GetValue('ProductName') -like 'Python 3.14*' } | ForEach-Object {
    "forgetting $($_.GetValue('ProductName'))"
    Remove-Item -Recurse "$products\$($_.PSChildName)", "HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Installer\UserData\S-1-5-18\Products\$($_.PSChildName)"
}

# The test builds the agent, with the Go and the caches of the person who runs this.
@"
@echo off
set PATH=$env:PATH
set GOCACHE=$(go env GOCACHE)
set GOMODCACHE=$(go env GOMODCACHE)
set GOPATH=$(go env GOPATH)
set GOFLAGS=-buildvcs=false
cd /d $PWD
go test -count=1 -v -timeout 20m -run TestLabSSH ./internal/agent/windowstest > $dir\log.txt 2>&1
echo %errorlevel% > $dir\code.txt
"@ | Set-Content -Encoding ascii "$dir\run.cmd"
$action = New-ScheduledTaskAction -Execute 'cmd.exe' -Argument "/c $dir\run.cmd"
$who = New-ScheduledTaskPrincipal -UserId 'S-1-5-18' -RunLevel Highest
Register-ScheduledTask -TaskName iglu-test -Action $action -Principal $who -Force | Out-Null
Start-ScheduledTask -TaskName iglu-test

$client = $null
while (-not (Test-Path "$dir\code.txt")) {
    Start-Sleep 2
    if (-not $client -and (Test-Path "$dir\password")) {
        Start-Sleep 1
        # The certificate is Windows' own, which nobody vouches for.
        New-Item -Force 'HKCU:\Software\Microsoft\Terminal Server Client' | Out-Null
        Set-ItemProperty 'HKCU:\Software\Microsoft\Terminal Server Client' AuthenticationLevelOverride 0 -Type DWord
        cmdkey /generic:TERMSRV/127.0.0.2 /user:iglu "/pass:$(Get-Content "$dir\password")"
        $client = Start-Process mstsc.exe -ArgumentList '/v:127.0.0.2 /w:1024 /h:768' -PassThru
    }
}
if ($client) { Stop-Process -Id $client.Id -Force -ErrorAction SilentlyContinue }
Get-Content "$dir\log.txt"
exit [int](Get-Content "$dir\code.txt").Trim()
