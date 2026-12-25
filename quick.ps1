$ErrorActionPreference = 'Stop'
$dir = 'C:\iglu-test'; New-Item -ItemType Directory -Force $dir | Out-Null
Get-PSDrive -PSProvider FileSystem | Format-Table Name, Used, Free
'== the journal'
$out = fsutil file layout 0x2000000000002 C: 2>&1; "exit $LASTEXITCODE"; $out | Select-Object -First 80
'== folders'
Get-ChildItem C:\ -Force | ForEach-Object { "$($_.Attributes) $($_.Name)" }
Get-ChildItem 'C:\Program Files', 'C:\Program Files (x86)', C:\ProgramData -Force | ForEach-Object FullName
Invoke-WebRequest https://github.com/anchore/syft/releases/download/v1.58.0/syft_1.58.0_windows_amd64.zip -OutFile $dir\syft.zip
if ((Get-FileHash $dir\syft.zip).Hash -ne 'DED1DC54FFA38B527EC49D075AE3725ED1B772582C0388A848CFDAEBBAE73D5F') { throw 'another syft' }
Expand-Archive $dir\syft.zip $dir\syft
$env:SYFT_CHECK_FOR_APP_UPDATE = 'false'
function Count($d) {
    $o = [IO.EnumerationOptions]::new(); $o.RecurseSubdirectories = $true; $o.IgnoreInaccessible = $true; $o.AttributesToSkip = 'ReparsePoint'
    $n = 0; $b = 0L; foreach ($f in [IO.DirectoryInfo]::new($d).EnumerateFiles('*', $o)) { $n++; $b += $f.Length }; '{0,9} files {1,7:n1} GB {2}' -f $n, ($b / 1GB), $d
}
function Parts($name, $root) {
    $w = [Diagnostics.Stopwatch]::StartNew()
    $p = Start-Process -PassThru -NoNewWindow -RedirectStandardOutput "$dir\$name.json" -RedirectStandardError "$dir\$name.log" "$dir\syft\syft.exe" "scan `"dir:$root`" -vv --output cyclonedx-json --override-default-catalogers image --select-catalogers=-file --exclude ./Windows/** --exclude `"./System Volume Information/**`""
    $null = $p.Handle
    if (-not $p.WaitForExit(1000 * 60 * 12)) { $p.Kill(); "${name}: STOPPED after 12 minutes" }
    "${name}: $($w.Elapsed) exit $($p.ExitCode), $((Get-Item "$dir\$name.json").Length) bytes, $([math]::Round($p.PeakWorkingSet64 / 1MB)) MB of memory"
    Get-Content "$dir\$name.log" | Select-String -NotMatch 'unable to|skipping|could not' | Select-Object -Last 60 | ForEach-Object { "   $_".Substring(0, [math]::Min(240, "   $_".Length)) }
}
'== counts'
foreach ($d in Get-ChildItem C:\ -Directory -Force | Where-Object { -not ($_.Attributes -band 'ReparsePoint') -and $_.Name -notin 'Windows', 'System Volume Information' }) { Count $d.FullName }
Parts programs 'C:\Program Files'
Parts disk 'C:\'
'== put aside'
$aside = 'C:\Windows\iglu-aside'; New-Item -ItemType Directory $aside | Out-Null; $n = 0
foreach ($d in 'C:\Android', 'C:\hostedtoolcache', 'C:\msys64', 'C:\vcpkg', 'C:\SeleniumWebDrivers', 'C:\cabal', 'C:\ghcup', 'C:\Miniconda', 'C:\Strawberry', 'C:\Julia', 'C:\rtools45', 'C:\tools', 'C:\Program Files (x86)\Android', 'C:\Program Files (x86)\Windows Kits', 'C:\Program Files (x86)\Microsoft SDKs', 'C:\Program Files\Microsoft Visual Studio', 'C:\Program Files (x86)\Microsoft Visual Studio', 'C:\Program Files\dotnet', 'C:\ProgramData\chocolatey', 'C:\ProgramData\Package Cache', 'C:\Program Files\MongoDB', 'C:\Program Files\PostgreSQL', 'C:\Program Files\LLVM', 'C:\Program Files\Azure Cosmos DB Emulator') {
    if (Test-Path $d) { $n++; try { [IO.Directory]::Move($d, "$aside\$n"); "moved $d" } catch { "STAYS $d $($_.Exception.Message)" } }
}
Parts rest 'C:\'
