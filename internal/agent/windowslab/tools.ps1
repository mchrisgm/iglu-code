$ErrorActionPreference = 'Continue'
$lab = "$HOME\lab"; New-Item -ItemType Directory -Force $lab, C:\labcreds, C:\lab | Out-Null
function Part($name, $block) { "::group::$name"; try { & $block 2>&1 | Out-String -Width 300 } catch { "FAILED: $_" }; '::endgroup::' }



Part 'SYSTEM by its number' {
  $name = 'lab-elevated'
  $s = New-Object -ComObject 'Schedule.Service'; $s.Connect(); $t = $s.NewTask($null)
  $xml = [xml]@"
<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <Principals><Principal id="Author"><UserId>S-1-5-18</UserId><RunLevel>HighestAvailable</RunLevel></Principal></Principals>
  <Settings><AllowStartOnDemand>true</AllowStartOnDemand><Enabled>true</Enabled></Settings>
  <Actions Context="Author"><Exec><Command>cmd</Command><Arguments>/c whoami &gt; C:\lab\who.txt</Arguments></Exec></Actions>
</Task>
"@
  $t.XmlText = $xml.OuterXml
  $f = $s.GetFolder('\')
  $f.RegisterTaskDefinition($name, $t, 6, 'S-1-5-18', $null, 5, $null) | Out-Null
  $f.GetTask("\$name").Run($null) | Out-Null
  Start-Sleep 4; Get-Content C:\lab\who.txt
}
Part 'the administrator by its number' {
  Get-LocalUser | Format-Table Name, SID, Enabled
  $admin = Get-LocalUser | Where-Object SID -like '*-500'
  Rename-LocalUser -SID $admin.SID -NewName Administrateur
  foreach ($i in 1, 2) { powershell.exe -NoProfile -Command "Get-LocalUser | Where-Object { `$_.SID -like '*-500' -and `$_.Name -ne 'Administrator' } | Rename-LocalUser -NewName Administrator"; "exit $LASTEXITCODE" }
  powershell.exe -NoProfile -Command "Get-LocalUser | Where-Object SID -like '*-500' | Disable-LocalUser"; "exit $LASTEXITCODE"
  Get-LocalUser | Format-Table Name, SID, Enabled
}
Part 'VS Code' {
  curl.exe -sSL -o C:\lab\vscode.exe 'https://vscode.download.prss.microsoft.com/dbazure/download/stable/5333c1dd678257d8b3d71cbd683e0923ad2d3d0d/VSCodeSetup-x64-1.151.1.exe'
  Start-Process C:\lab\vscode.exe -ArgumentList '/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART', '/MERGETASKS=!runcode,addtopath' -Wait
  $code = 'C:\Program Files\Microsoft VS Code'
  Get-ChildItem $code | Format-Table Name
  Get-ChildItem $code\5333c1dd67\resources\app\*.json | Select-Object FullName
  Get-ChildItem $code -Recurse -Depth 3 -Filter bin | Select-Object FullName
  New-Item -ItemType Directory -Force "$code\bootstrap\extensions" | Out-Null
  foreach ($x in @(@('charliermarsh', 'ruff', '2026.102.0', 'win32-x64'), @('esbenp', 'prettier-vscode', '12.4.0', 'universal'))) {
    $u = "https://open-vsx.org/api/$($x[0])/$($x[1])/$($x[3])/$($x[2])"
    $m = curl.exe -sSL $u | ConvertFrom-Json
    "$u -> $($m.files.download)"
    curl.exe -sSL -o "$code\bootstrap\extensions\$($x[1]).vsix" $m.files.download
  }
  Get-ChildItem "$code\bootstrap\extensions"
  # A person who may have one of the two only.
  New-Item -Force HKLM:\SOFTWARE\Policies\Microsoft\VSCode | Out-Null
  Set-ItemProperty HKLM:\SOFTWARE\Policies\Microsoft\VSCode AllowedExtensions '{"charliermarsh.ruff":true}'
  net user labuser Not-A-Real-1! /add
  $cred = New-Object PSCredential 'labuser', (ConvertTo-SecureString 'Not-A-Real-1!' -AsPlainText -Force)
  icacls C:\lab /grant '*S-1-1-0:(OI)(CI)F' | Out-Null
  Start-Process "$code\Code.exe" -Credential $cred -LoadUserProfile -UseNewEnvironment -WorkingDirectory C:\lab -ArgumentList '--verbose', '--disable-gpu', '--no-sandbox' -RedirectStandardOutput C:\lab\code.txt -RedirectStandardError C:\lab\codeerr.txt
  Start-Sleep 60
  Get-ChildItem C:\Users\labuser\.vscode\extensions -ErrorAction SilentlyContinue | Format-Table Name
  Get-Content C:\Users\labuser\.vscode\extensions\extensions.json -ErrorAction SilentlyContinue
  Get-Content C:\lab\code.txt, C:\lab\codeerr.txt | Select-Object -Last 60
  Get-ChildItem C:\Users\labuser\AppData\Roaming\Code\logs -Recurse -Filter *.log | ForEach-Object { "== $($_.FullName)"; Get-Content $_.FullName | Select-String -Pattern 'ext|error' | Select-Object -First 25 }
}

