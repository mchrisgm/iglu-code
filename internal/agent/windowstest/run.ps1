# Runs the test as LocalSystem, like the agent's service, and signs in to the
# desktop when the test asks for it (.github/workflows/windows.yml). Only for a
# machine that is thrown away.
$ErrorActionPreference = 'Stop'
$dir = 'C:\iglu-test'
New-Item -ItemType Directory -Force $dir | Out-Null

# A new Windows has no Python. GitHub's may have the one that the template
# installs, and Python's installer cannot take that over as LocalSystem.
# Pip goes first, because removing it runs Python.
foreach ($try in 1..3) {
    Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\{*' |
        Where-Object { $_.PSObject.Properties['DisplayName'] -and $_.DisplayName -like 'Python 3.14*' -and $_.PSChildName -like '{*}' } |
        Sort-Object { $_.DisplayName -notlike '* pip *' } | ForEach-Object {
            $p = Start-Process msiexec.exe -ArgumentList '/x', $_.PSChildName, '/qn', '/norestart', '/l*v', "C:\Windows\Temp\remove-$try.log" -Wait -PassThru
            "removed $($_.DisplayName): $($p.ExitCode)"
        }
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
go test -count=1 -v -timeout 40m ./internal/agent/windowstest > $dir\log.txt 2>&1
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
