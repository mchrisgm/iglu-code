# Run by iglu-agent with JSON on its input, in the copy of an igloo that becomes a team
# template (spec §12.16): ends what the user runs, and with "remove" removes the account,
# its folders and the user's scheduled tasks. "ca" is Iglu's own certificate as it is now.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'  # else it is written to the errors, as XML
trap { [Console]::Error.WriteLine("$_"); exit 1 }
$in = [Console]::In.ReadToEnd() | ConvertFrom-Json
$sid = (Get-LocalUser -Name $in.user).SID.Value

if (-not $in.remove) {
    Disable-LocalUser -SID $sid
    for ($i = 0; $i -lt 20; $i++) {
        $left = @(Get-CimInstance Win32_Process | Where-Object { (Invoke-CimMethod -InputObject $_ -MethodName GetOwnerSid -ErrorAction SilentlyContinue).Sid -eq $sid })
        if (-not $left) { break }
        $left | ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }
        Start-Sleep 1
    }
    # Windows lets go of the user's part of the registry a moment later, or not at all if a program had it open.
    foreach ($hive in "${sid}_Classes", $sid) {
        for ($i = 0; $i -lt 30; $i++) {
            cmd.exe /c "reg.exe query HKU\$hive >nul 2>&1"
            if ($LASTEXITCODE) { break }
            if ($i -gt 5) { cmd.exe /c "reg.exe unload HKU\$hive >nul 2>&1" }
            if ($i -in 1, 8, 28) {
                "== $hive, try $i" >> C:\iglu-test\handles.txt
                cmd.exe /c "reg.exe unload HKU\$hive 2>&1" >> C:\iglu-test\handles.txt
                C:\iglu-test\handle64.exe -accepteula -nobanner -a $sid >> C:\iglu-test\handles.txt
                Get-ItemProperty "HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\ProfileList\$sid" >> C:\iglu-test\handles.txt
                Get-WinEvent -FilterHashtable @{ LogName = 'Application'; ProviderName = 'Microsoft-Windows-User Profiles Service' } -MaxEvents 6 -ErrorAction SilentlyContinue | Format-List TimeCreated, Id, Message >> C:\iglu-test\handles.txt
            }
            if ($i -eq 29) { throw "Windows still uses $($in.user)'s part of the registry" }
            Start-Sleep 1
        }
    }
    Stop-Service -Name WSearch -Force -ErrorAction SilentlyContinue # its index has the text of the user's files
    exit 0
}

Get-ScheduledTask | Where-Object { $_.Principal.UserId -in $sid, $in.user, "$env:COMPUTERNAME\$($in.user)" } | Unregister-ScheduledTask -Confirm:$false
Get-CimInstance Win32_UserProfile -Filter "SID='$sid'" | Remove-CimInstance
Remove-LocalUser -SID $sid

$ca = New-Object Security.Cryptography.X509Certificates.X509Certificate2 (, [Text.Encoding]::ASCII.GetBytes($in.ca))
Get-ChildItem Cert:\LocalMachine\Root | Where-Object Subject -eq $ca.Subject | Remove-Item
$roots = New-Object Security.Cryptography.X509Certificates.X509Store 'Root', 'LocalMachine'
$roots.Open('ReadWrite')
$roots.Add($ca)
$roots.Close()

# What cloudbase-init has done, which a new igloo needs again, and Windows' own notes of files.
Remove-Item -Recurse 'HKLM:\SOFTWARE\Cloudbase Solutions\Cloudbase-Init' -ErrorAction SilentlyContinue
cmd.exe /c 'vssadmin.exe delete shadows /all /quiet >nul 2>&1 & fsutil.exe usn deletejournal /d C: >nul 2>&1'
exit 0
