$ErrorActionPreference = 'Continue'
$m = 'C:\Program Files\Iglu-mise\mise\bin'
$env:MISE_DATA_DIR = 'C:\ProgramData\Iglu\mise'; $env:MISE_SYSTEM_CONFIG_DIR = 'C:\ProgramData\Iglu\public\mise'; $env:MISE_AUTO_INSTALL = '0'; $env:MISE_OFFLINE = '1'
$env:Path = "C:\ProgramData\Iglu\runtimes\.wrappers;C:\ProgramData\Iglu\mise\shims;$env:SystemRoot\System32;$env:SystemRoot;$env:SystemRoot\System32\WindowsPowerShell\v1.0;C:\Program Files\Git\cmd"
whoami; whoami /groups | Select-String 'Admin|High|Medium'
"profile $env:USERPROFILE"
function Try-It([string]$what, [scriptblock]$do) { $t = Measure-Command { $script:o = & $do 2>&1 | Select-Object -First 6 | Out-String; $script:c = $LASTEXITCODE }; "-- $what ($c, $([int]$t.TotalMilliseconds) ms): $($o.Trim())" }
New-Item -ItemType Directory -Force C:\labuser\a, C:\labuser\b, C:\labuser\c, C:\labuser\rs | Out-Null
Set-Location C:\labuser
Try-It 'python without mise on PATH' { python --version }
Try-It 'where' { where.exe python pip node npm }
$env:Path += ";$m"
Try-It 'python with mise on PATH' { python --version }
Try-It 'pip' { pip --version }
Try-It 'node' { node --version }
Try-It 'npm' { npm --version }
Try-It 'npm prefix' { npm prefix -g }
Try-It 'npx' { npx --version }
Try-It 'java' { java -version }
Try-It 'javac' { javac -version }
Try-It 'JAVA_HOME' { mise env }
Try-It 'go' { go version }
Try-It 'cargo' { cargo --version }
Set-Content -Encoding ascii C:\labuser\a\.python-version '3.12.16'
Set-Location C:\labuser\a; Try-It 'python in a (3.12 pin)' { python --version }
Set-Content -Encoding ascii C:\labuser\b\.tool-versions 'python 3.12.16'
Set-Location C:\labuser\b; Try-It 'python in b (.tool-versions)' { python --version }
Set-Content -Encoding ascii C:\labuser\c\.python-version '3.9.1'
Set-Location C:\labuser\c; Try-It 'python in c (missing 3.9.1)' { python --version }
Set-Content -Encoding ascii C:\labuser\c\.mise.local.toml "# Written by Iglu`n[tools]`n`"python`" = `"3.12.16`""
Try-It 'python in c (override)' { python --version }
Set-Content -Encoding ascii C:\labuser\c\mise.toml "[tools]`npython = `"3.9.1`"`n[env]`nX = `"1`""
Try-It 'python in c (mise.toml with env, override)' { python --version }
Set-Location C:\labuser\rs
Set-Content -Encoding ascii main.rs 'fn main() { println!("rust works"); }'
Try-It 'rustc' { rustc main.rs; .\main.exe }
Set-Location C:\labuser
Try-It 'pip install' { pip install --disable-pip-version-check six }
Try-It 'write to the runtimes' { New-Item C:\ProgramData\Iglu\runtimes\python\3.13.18\x -ErrorAction Stop }
Try-It 'write to the shims' { New-Item C:\ProgramData\Iglu\mise\shims\x -ErrorAction Stop }
Try-It 'bash' { & 'C:\Program Files\Git\bin\bash.exe' -lc 'type python; python --version; npm --version; cd /c/labuser/a && python --version' }
Try-It 'exit code' { python -c 'import sys; sys.exit(7)' }
Try-It 'stdin' { 'print(6*7)' | python - }
Try-It 'R' { & C:\ProgramData\Iglu\runtimes\r\4.6.2\bin\Rscript.exe -e 'cat(R.version.string, .libPaths(), Sys.getenv(\"R_LIBS_USER\"))' }
$env:DOTNET_ROOT = 'C:\ProgramData\Iglu\runtimes\dotnet\9.0.321'; $env:DOTNET_CLI_TELEMETRY_OPTOUT = '1'
Try-It 'dotnet' { & "$env:DOTNET_ROOT\dotnet.exe" --info }
Try-It 'mise ls' { mise ls }
Try-It 'mise doctor' { mise doctor }
'USER is done'
