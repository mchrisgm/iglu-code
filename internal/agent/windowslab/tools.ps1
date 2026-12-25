$ErrorActionPreference = 'Continue'
$lab = "$HOME\lab"; New-Item -ItemType Directory -Force $lab, C:\labcreds, C:\lab | Out-Null
function Part($name, $block) { "::group::$name"; try { & $block 2>&1 | Out-String -Width 300 } catch { "FAILED: $_" }; '::endgroup::' }

Part 'cargo type' {
  Set-Content -NoNewline -Path C:\labcreds\cargo -Value 'Basic dTpw'
  Get-ChildItem C:\labcreds
  cmd /c type C:\labcreds\cargo
  python -c "import subprocess; print(subprocess.run(['cmd','/c','type','C:\\labcreds\\cargo'], capture_output=True))"
}
Part 'SQLite ODBC' {
  curl.exe -sSL -o C:\lab\sqliteodbc.exe http://www.ch-werner.de/sqliteodbc/sqliteodbc_w64.exe
  (Get-FileHash C:\lab\sqliteodbc.exe).Hash
  $p = Start-Process C:\lab\sqliteodbc.exe -ArgumentList '/S' -PassThru
  if (-not $p.WaitForExit(90000)) { 'it still runs'; Get-Process | Where-Object MainWindowTitle | Format-Table Name, MainWindowTitle } else { "exit $($p.ExitCode)" }
  Get-OdbcDriver -Platform 64-bit | Format-Table Name, @{n='dll';e={$_.Attribute['Driver']}}
  Get-ChildItem 'C:\Program Files\SQLite*' -Recurse | Select-Object -First 30 FullName
  $c = New-Object System.Data.Odbc.OdbcConnection 'Driver={SQLite3 ODBC Driver};Database=C:\lab\x.db'
  $c.Open(); $q = $c.CreateCommand(); $q.CommandText = 'select sqlite_version()'; $q.ExecuteScalar(); $c.Close()
}
Part 'Oracle ODBC' {
  $b = 'https://download.oracle.com/otn_software/nt/instantclient/2326400'
  foreach ($n in 'basiclite', 'odbc') { curl.exe -sSL -o "C:\lab\$n.zip" "$b/instantclient-$n-windows.x64-23.26.4.0.0.zip"; (Get-FileHash "C:\lab\$n.zip").Hash; Expand-Archive "C:\lab\$n.zip" C:\Oracle -Force }
  Get-ChildItem C:\Oracle -Recurse | Select-Object -First 60 FullName, Length
  $dir = (Get-ChildItem C:\Oracle -Directory -Filter 'instantclient_*' | Select-Object -First 1).FullName
  Push-Location $dir
  $p = Start-Process "$dir\odbc_install.exe" -WorkingDirectory $dir -PassThru -RedirectStandardOutput C:\lab\o.txt -RedirectStandardError C:\lab\e.txt
  if (-not $p.WaitForExit(60000)) { 'it still runs'; Get-Process | Where-Object MainWindowTitle | Format-Table Name, MainWindowTitle } else { "exit $($p.ExitCode)" }
  Get-Content C:\lab\o.txt, C:\lab\e.txt
  Pop-Location
  Get-OdbcDriver -Platform 64-bit | Format-Table Name, @{n='dll';e={$_.Attribute['Driver']}}
  reg query 'HKLM\SOFTWARE\ODBC\ODBCINST.INI' /s | Select-String -Context 0,12 'Oracle'
  foreach ($path in $env:PATH, "$dir;$env:PATH") {
    $env:PATH = $path; $env:TNS_ADMIN = 'C:\lab'
    Set-Content C:\lab\tnsnames.ora "IGLU_X =`n  (DESCRIPTION = (ADDRESS = (PROTOCOL = TCP)(HOST = 127.0.0.1)(PORT = 1))`n    (CONNECT_DATA = (SERVICE_NAME = x)))"
    $driver = (Get-OdbcDriver -Name 'Oracle*' -Platform 64-bit | Select-Object -First 1).Name
    powershell -NoProfile -Command "`$c = New-Object System.Data.Odbc.OdbcConnection 'Driver={$driver};Dbq=IGLU_X;Uid=a;Pwd=b'; `$c.Open()"
  }
}
Part 'VS Code' {
  curl.exe -sSL -o C:\lab\vscode.exe 'https://vscode.download.prss.microsoft.com/dbazure/download/stable/5333c1dd678257d8b3d71cbd683e0923ad2d3d0d/VSCodeSetup-x64-1.151.1.exe'
  Start-Process C:\lab\vscode.exe -ArgumentList '/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART', '/MERGETASKS=!runcode,addtopath' -Wait
  $code = 'C:\Program Files\Microsoft VS Code'
  Get-ChildItem $code | Format-Table Name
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
  net user labuser Not-A-Real-Pass-1! /add
  $cred = New-Object PSCredential 'labuser', (ConvertTo-SecureString 'Not-A-Real-Pass-1!' -AsPlainText -Force)
  icacls C:\lab /grant '*S-1-1-0:(OI)(CI)F' | Out-Null
  Start-Process "$code\Code.exe" -Credential $cred -LoadUserProfile -WorkingDirectory C:\lab -ArgumentList '--verbose', '--disable-gpu', '--no-sandbox' -RedirectStandardOutput C:\lab\code.txt -RedirectStandardError C:\lab\codeerr.txt
  Start-Sleep 60
  Get-ChildItem C:\Users\labuser\.vscode\extensions -ErrorAction SilentlyContinue | Format-Table Name
  Get-Content C:\Users\labuser\.vscode\extensions\extensions.json -ErrorAction SilentlyContinue
  Get-Content C:\lab\code.txt, C:\lab\codeerr.txt | Select-Object -Last 60
  Get-ChildItem C:\Users\labuser\AppData\Roaming\Code\logs -Recurse -Filter *.log | ForEach-Object { "== $($_.FullName)"; Get-Content $_.FullName | Select-String -Pattern 'ext|error' | Select-Object -First 25 }
}
