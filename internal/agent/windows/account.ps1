# Run by iglu-agent with JSON on its input (spec §12.18): the user, whether they
# are an administrator, and the new password unless it stays as it is.
# Groups go by SID, because their names are in Windows' own language.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'  # else it is written to the errors, as XML
trap { [Console]::Error.WriteLine("$_"); exit 1 }
$in = [Console]::In.ReadToEnd() | ConvertFrom-Json
$there = Get-LocalUser -Name $in.user -ErrorAction SilentlyContinue
if ($in.password) {
    $password = ConvertTo-SecureString $in.password -AsPlainText -Force
    if ($there) {
        Set-LocalUser -Name $in.user -Password $password -PasswordNeverExpires $true -UserMayChangePassword $false
        Enable-LocalUser -Name $in.user
    } else {
        New-LocalUser -Name $in.user -Password $password -PasswordNeverExpires -UserMayNotChangePassword -AccountNeverExpires -Description 'Signs in through Iglu' | Out-Null
    }
} elseif (-not $there) {
    exit 0
}

function Set-Member([string]$group, [bool]$in_it) {
    $sid = (Get-LocalUser -Name $in.user).SID.Value
    $members = @(([ADSI]"WinNT://./$((Get-LocalGroup -SID $group).Name),group").Invoke('Members') |
        ForEach-Object { (New-Object Security.Principal.SecurityIdentifier ($_.GetType().InvokeMember('objectSid', 'GetProperty', $null, $_, $null), 0)).Value })
    if ($in_it -and $members -notcontains $sid) { Add-LocalGroupMember -SID $group -Member $sid }
    if (-not $in_it -and $members -contains $sid) { Remove-LocalGroupMember -SID $group -Member $sid }
}
Set-Member 'S-1-5-32-545' $true        # Users
Set-Member 'S-1-5-32-555' $true        # Remote Desktop Users
Set-Member 'S-1-5-32-544' $in.admin    # Administrators

# Remote desktop is on, over TLS, and asks for the password before it shows a
# screen (network level authentication).
$ts = 'HKLM:\SYSTEM\CurrentControlSet\Control\Terminal Server'
Set-ItemProperty -Path $ts -Name fDenyTSConnections -Value 0 -Type DWord
Set-ItemProperty -Path "$ts\WinStations\RDP-Tcp" -Name UserAuthentication -Value 1 -Type DWord
Set-ItemProperty -Path "$ts\WinStations\RDP-Tcp" -Name SecurityLayer -Value 2 -Type DWord
Set-Service -Name TermService -StartupType Automatic
Start-Service -Name TermService
