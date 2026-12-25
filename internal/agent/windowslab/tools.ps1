$ErrorActionPreference = 'Continue'
$lab = "$HOME\lab"; New-Item -ItemType Directory -Force $lab, C:\labcreds, C:\lab | Out-Null
function Part($name, $block) { "::group::$name"; try { & $block 2>&1 | Out-String -Width 300 } catch { "FAILED: $_" }; '::endgroup::' }


Part 'cargo' {
  Set-Content C:\labcreds\server.py @"
import http.server
class H(http.server.BaseHTTPRequestHandler):
  def do_GET(self):
    a = self.headers.get('Authorization')
    open(r'C:\labcreds\log.txt', 'a').write(f'GET {self.path} auth={a}\n')
    self.send_response(200 if a else 401); self.send_header('WWW-Authenticate', 'Basic'); self.end_headers()
    if a: self.wfile.write(b'{"dl":"http://127.0.0.1:9000/dl","auth-required":true}')
http.server.HTTPServer(('127.0.0.1', 9000), H).serve_forever()
"@
  $p = Start-Process python -ArgumentList 'C:\labcreds\server.py' -PassThru -WindowStyle Hidden
  Start-Sleep 3
  New-Item -ItemType Directory -Force C:\Users\.cargo, $lab\cargo\src | Out-Null; Set-Location $lab\cargo
  Set-Content -NoNewline -Path C:\labcreds\cargo -Value 'Basic dTpw'
  Get-ChildItem C:\labcreds
  Set-Content Cargo.toml "[package]`nname = ""x""`nversion = ""0.1.0""`nedition = ""2021""`n[dependencies]`nserde = ""1"""
  Set-Content src\lib.rs ''
  foreach ($c in '"cargo:token-from-stdout cmd /c type C:\\labcreds\\cargo"', '["cargo:token-from-stdout", "cmd", "/c", "type", "C:\\labcreds\\cargo"]', '["cargo:token-from-stdout", "cmd", "/c", "type C:\\labcreds\\cargo"]', '["cargo:token-from-stdout", "cmd", "/c", "echo %CD% & dir C:\\labcreds 1>&2"]', '["cargo:token-from-stdout", "C:\\Program Files\\Git\\usr\\bin\\cat.exe", "C:/labcreds/cargo"]', '["cargo:token-from-stdout", "C:\\Windows\\System32\\more.com", "C:\\labcreds\\cargo"]') {
    "== $c"
    Set-Content C:\Users\.cargo\config.toml "[source.crates-io]`nreplace-with = ""iglu""`n`n[registries.iglu]`nindex = ""sparse+http://127.0.0.1:9000/cargo/""`ncredential-provider = $c`n"
    Remove-Item C:\labcreds\log.txt -ErrorAction SilentlyContinue
    cargo fetch
    Get-Content C:\labcreds\log.txt
  }
  Stop-Process -Id $p.Id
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
  net user labuser Not-A-Real-1! /add
  $cred = New-Object PSCredential 'labuser', (ConvertTo-SecureString 'Not-A-Real-1!' -AsPlainText -Force)
  icacls C:\lab /grant '*S-1-1-0:(OI)(CI)F' | Out-Null
  Start-Process "$code\Code.exe" -Credential $cred -LoadUserProfile -WorkingDirectory C:\lab -ArgumentList '--verbose', '--disable-gpu', '--no-sandbox' -RedirectStandardOutput C:\lab\code.txt -RedirectStandardError C:\lab\codeerr.txt
  Start-Sleep 60
  Get-ChildItem C:\Users\labuser\.vscode\extensions -ErrorAction SilentlyContinue | Format-Table Name
  Get-Content C:\Users\labuser\.vscode\extensions\extensions.json -ErrorAction SilentlyContinue
  Get-Content C:\lab\code.txt, C:\lab\codeerr.txt | Select-Object -Last 60
  Get-ChildItem C:\Users\labuser\AppData\Roaming\Code\logs -Recurse -Filter *.log | ForEach-Object { "== $($_.FullName)"; Get-Content $_.FullName | Select-String -Pattern 'ext|error' | Select-Object -First 25 }
}

Part 'ttyd' {
  curl.exe -sSL -o C:\lab\ttyd.exe https://github.com/tsl0922/ttyd/releases/download/1.7.7/ttyd.win32.exe
  (Get-FileHash C:\lab\ttyd.exe).Hash
  $p = Start-Process C:\lab\ttyd.exe -ArgumentList '--port', '8084', '--writable', '--cwd', 'C:\Users\Public', 'powershell.exe', '-NoLogo' -PassThru -RedirectStandardOutput C:\lab\t.txt -RedirectStandardError C:\lab\te.txt
  Start-Sleep 3
  Set-Content C:\lab\t.js @"
const ws = new WebSocket('ws://127.0.0.1:8084/ws', ['tty']); ws.binaryType = 'arraybuffer'
const say = (s) => ws.send(new TextEncoder().encode(s))
ws.onopen = () => { say(JSON.stringify({ AuthToken: '', columns: 100, rows: 30 })); setTimeout(() => say('0echo (6*7); pwd; `$PSVersionTable.PSVersion.ToString(); whoami\r'), 4000); setTimeout(() => process.exit(0), 9000) }
ws.onmessage = (m) => console.log(JSON.stringify(Buffer.from(m.data).toString()))
ws.onerror = (e) => console.log('error', e.message)
"@
  node --version; node C:\lab\t.js
  curl.exe -sS -o NUL -w '%{http_code} %{size_download}\n' http://127.0.0.1:8084/
  Get-Process ttyd, powershell, conhost, OpenConsole -ErrorAction SilentlyContinue | Format-Table Name, Id
  Start-Sleep 2
  Get-Process powershell -ErrorAction SilentlyContinue | Format-Table Name, Id
  Stop-Process -Id $p.Id
  Get-Content C:\lab\t.txt, C:\lab\te.txt
}
Part 'OpenSSH' {
  Get-ChildItem C:\Windows\System32\OpenSSH | Format-Table Name, Length
  C:\Windows\System32\OpenSSH\ssh.exe -V
  Get-Service sshd, ssh-agent -ErrorAction SilentlyContinue | Format-Table Name, Status, StartType
  Get-WindowsCapability -Online -Name 'OpenSSH*' | Format-Table Name, State
}
Part 'tools' {
  Get-Command mise, uv, gitleaks, jq, pre-commit, ruff, prettier, pwsh -ErrorAction SilentlyContinue | Format-Table Name, Source
  Get-ChildItem 'C:\Program Files\Git\usr\bin' -Filter *.exe | Select-Object -ExpandProperty Name | Out-String
}
