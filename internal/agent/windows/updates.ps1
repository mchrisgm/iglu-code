# Run by iglu-agent (spec §12.18): installs the security updates that Windows
# Update offers and prints them as JSON. An update that asks a question, or
# whose licence nobody has accepted, is left to the person.
# Source: https://learn.microsoft.com/en-us/windows/win32/wua_sdk/searching--downloading--and-installing-updates
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'  # else it is written to the errors, as XML
trap { [Console]::Error.WriteLine("$_"); exit 1 }
$kinds = @(
    '0fa1201d-4330-4fa8-8ae9-b877473b6441', # Security Updates
    'e6cf1350-c01b-414d-a61f-263d14d133b4', # Critical Updates
    'e0789628-ce08-4437-be74-2495b842f43b'  # Definition Updates
)
$session = New-Object -ComObject Microsoft.Update.Session
$session.ClientApplicationID = 'iglu-agent'
$found = $session.CreateUpdateSearcher().Search("IsInstalled=0 and IsHidden=0 and Type='Software'").Updates
$take = New-Object -ComObject Microsoft.Update.UpdateColl
foreach ($u in $found) {
    $wanted = @($u.Categories | Where-Object { $kinds -contains $_.CategoryID }).Count -gt 0
    if ($wanted -and $u.EulaAccepted -and -not $u.InstallationBehavior.CanRequestUserInput) { [void]$take.Add($u) }
}
$changed = @()
$restart = $false
if ($take.Count -gt 0) {
    $get = $session.CreateUpdateDownloader()
    $get.Updates = $take
    [void]$get.Download()
    $install = $session.CreateUpdateInstaller()
    $install.Updates = $take
    $result = $install.Install()
    $restart = [bool]$result.RebootRequired
    for ($i = 0; $i -lt $take.Count; $i++) {
        if (@(2, 3) -contains $result.GetUpdateResult($i).ResultCode) { # succeeded, perhaps with errors
            $changed += @{ name = $take.Item($i).Title; from = ''; to = (@($take.Item($i).KBArticleIDs) | ForEach-Object { "KB$_" }) -join ', ' }
        }
    }
}
ConvertTo-Json -Compress -Depth 4 @{ changed = @($changed); restart = $restart }
