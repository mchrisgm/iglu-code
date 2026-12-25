# Lab: do the language builds, mise and R's installer work as the design has them?
$ErrorActionPreference = 'Continue'
$ProgressPreference = 'SilentlyContinue'
$w = 'C:\lab'; $root = 'C:\ProgramData\Iglu\runtimes'; $mise = 'C:\ProgramData\Iglu\mise'
New-Item -ItemType Directory -Force $w, $root, $mise, 'C:\ProgramData\Iglu\public\mise' | Out-Null
icacls C:\ProgramData\Iglu /inheritance:r /grant:r '*S-1-5-18:(OI)(CI)F' '*S-1-5-32-544:(OI)(CI)F' '*S-1-5-32-545:(OI)(CI)RX' | Out-Null
$get = @{
  'mise.zip' = 'https://github.com/jdx/mise/releases/download/v2026.12.14/mise-v2026.12.14-windows-x64.zip'
  'python-3.12.16' = 'https://github.com/astral-sh/python-build-standalone/releases/download/20261215/cpython-3.12.16%2B20261215-x86_64-pc-windows-msvc-install_only.tar.gz'
  'python-3.13.18' = 'https://github.com/astral-sh/python-build-standalone/releases/download/20261215/cpython-3.13.18%2B20261215-x86_64-pc-windows-msvc-install_only.tar.gz'
  'node-24.24.0' = 'https://nodejs.org/dist/v24.24.0/node-v24.24.0-win-x64.zip'
  'go-1.27.5' = 'https://go.dev/dl/go1.27.5.windows-amd64.zip'
  'java-21.0.13.1+2' = 'https://github.com/adoptium/temurin21-binaries/releases/download/jdk-21.0.13.1%2B2/OpenJDK21U-jdk_x64_windows_hotspot_21.0.13.1_2.zip'
  'rust-1.101.0' = 'https://static.rust-lang.org/dist/2026-12-24/rust-1.101.0-x86_64-pc-windows-gnu.tar.xz'
  'dotnet-9.0.321' = 'https://builds.dotnet.microsoft.com/dotnet/Sdk/9.0.321/dotnet-sdk-9.0.321-win-x64.zip'
  'r-4.6.2' = 'https://cloud.r-project.org/bin/windows/base/old/4.6.2/R-4.6.2-win.exe'
  'r-4.5.3' = 'https://cloud.r-project.org/bin/windows/base/old/4.5.3/R-4.5.3-win.exe'
}
$get.GetEnumerator() | ForEach-Object -Parallel { curl.exe -sSfL --retry 3 -o "C:\lab\$($_.Key)" $_.Value; "$($_.Key) $LASTEXITCODE" } -ThrottleLimit 10
C:\Windows\System32\tar.exe --version
Expand-Archive -Force "$w\mise.zip" 'C:\Program Files\Iglu-mise'
$m = 'C:\Program Files\Iglu-mise\mise\bin'
$env:MISE_DATA_DIR = $mise; $env:MISE_SYSTEM_CONFIG_DIR = 'C:\ProgramData\Iglu\public\mise'; $env:MISE_AUTO_INSTALL = '0'; $env:MISE_OFFLINE = '1'
"[settings]`nidiomatic_version_file_enable_tools = [`"python`", `"node`", `"java`", `"go`"]`n`n[tools]`npython = `"3.13.18`"`nnode = `"24.24.0`"`ngo = `"1.27.5`"`njava = `"21.0.13.1+2`"`nrust = `"1.101.0`"" | Set-Content -Encoding utf8 "$env:MISE_SYSTEM_CONFIG_DIR\config.toml"
whoami
foreach ($name in 'python-3.12.16', 'python-3.13.18', 'node-24.24.0', 'go-1.27.5', 'java-21.0.13.1+2', 'rust-1.101.0', 'dotnet-9.0.321') {
  $lang, $version = $name -split '-', 2
  $to = "$root\$lang\$version"; $un = "$root\$lang\.unpack"
  New-Item -ItemType Directory -Force $un | Out-Null
  $t = Measure-Command { Push-Location $un; C:\Windows\System32\tar.exe -xf "$w\$name" --no-same-owner 2>&1 | Out-Host; $script:code = $LASTEXITCODE; Pop-Location }
  $top = @(Get-ChildItem $un)
  "== $name tar $code in $([int]$t.TotalSeconds) s: $($top.Name -join ' ')"
  $from = if ($top.Count -eq 1 -and $top[0].PSIsContainer) { $top[0].FullName } else { $un }
  if ($lang -eq 'rust') {
    $t = Measure-Command { & 'C:\Program Files\Git\bin\sh.exe' -c 'cd "$1" && sh install.sh --prefix="$2" --without=rust-docs,rust-docs-json-preview --disable-ldconfig' sh $from.Replace('\', '/') "$un/.installed".Replace('\', '/') 2>&1 | Select-Object -Last 8 | Out-Host; $script:code = $LASTEXITCODE }
    "install.sh $code in $([int]$t.TotalSeconds) s"
    $from = "$un\.installed"; Get-ChildItem $from, "$from\bin", "$from\lib\rustlib" | ForEach-Object FullName
  }
  Move-Item $from $to
  Remove-Item -Recurse -Force $un -ErrorAction SilentlyContinue
  if ($lang -ne 'dotnet') { & "$m\mise.exe" link --force "$lang@$version" $to 2>&1 | Out-Host; "mise link $LASTEXITCODE" }
}
foreach ($v in '4.6.2', '4.5.3') {
  Copy-Item "$w\r-$v" "$w\r-$v.exe"
  $t = Measure-Command { $script:p = Start-Process "$w\r-$v.exe" -ArgumentList '/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART', '/NOICONS', '/TASKS=""', '/COMPONENTS=main,x64,translations', "/DIR=$root\r\$v" -Wait -PassThru }
  "== R $v $($p.ExitCode) in $([int]$t.TotalSeconds) s"; Get-ChildItem "$root\r\$v" | ForEach-Object Name
}
Get-ChildItem 'HKLM:\SOFTWARE\R-core' -Recurse -ErrorAction SilentlyContinue | Out-String
Get-ChildItem 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall' | Where-Object { $_.PSChildName -like 'R for*' } | ForEach-Object { $_.PSChildName; $_.GetValue('UninstallString') }
& "$m\mise.exe" reshim 2>&1 | Out-Host; "reshim $LASTEXITCODE"
Get-ChildItem $mise -Recurse -Depth 2 | ForEach-Object { "$($_.FullName) $($_.LinkType) $($_.Target)" } | Select-Object -First 120
icacls "$mise\shims"
foreach ($v in '3.12.16', '3.13.18') {
  & "$root\python\$v\python.exe" -m pip install --quiet --disable-pip-version-check ipykernel 2>&1 | Out-Host
  & "$root\python\$v\python.exe" -c 'import ipykernel, sys; print(sys.version, ipykernel.__version__)'
}
$env:R_PROFILE = "$w\Rprofile.site"; 'options(repos = c(CRAN = "https://cloud.r-project.org"))' | Set-Content $env:R_PROFILE
& "$root\r\4.6.2\bin\R.exe" --no-echo -e 'print(getOption(\"repos\")); install.packages(\"IRkernel\", lib = .Library)' 2>&1 | Select-Object -Last 12 | Out-Host
& "$root\r\4.6.2\bin\R.exe" --no-echo -e 'quit(status = !requireNamespace(\"IRkernel\", quietly = TRUE))'; "IRkernel $LASTEXITCODE"
& "$m\mise.exe" reshim 2>&1 | Out-Host
$t = Measure-Command { $script:p = Start-Process "$root\r\4.5.3\unins000.exe" -ArgumentList '/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART' -Wait -PassThru }
"uninstalled R 4.5.3: $($p.ExitCode) in $($t.TotalSeconds) s; there: $(Test-Path "$root\r\4.5.3")"
& "$m\mise.exe" doctor 2>&1 | Select-Object -First 80 | Out-Host
'SYSTEM is done'
