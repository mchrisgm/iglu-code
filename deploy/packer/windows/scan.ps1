# Writes down what is in the finished template, before it is sealed (spec §12.7):
# the manifest, the SBOM and the vulnerability report that iglu-admin stores.
# Trivy knows the packages inside programs; what Windows itself lacks is up to
# Windows Update, which ran before this.
param([string]$Folder = 'C:\Program Files')
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$version = '0.77.0'
$sha256 = 'A9EDB7F1FA8CC1617368DC9012A949448F37E0649F3995028BF15D0915115CEB'
$work = 'C:\iglu-build'
$programs = 'C:\Program Files\Iglu'

function Write-Json([string]$name, $value) { # without the mark that Windows PowerShell puts first
    [IO.File]::WriteAllText("$work\$name", (ConvertTo-Json -Compress -Depth 5 $value))
}

$has = & "$programs\publish\inventory.ps1"
$agent = & "$programs\iglu-agent.exe" -version
# NVIDIA's 582.99 is 32.0.15.8299 in Windows.
$driver = (Get-WindowsDriver -Online | Where-Object ProviderName -eq NVIDIA | Select-Object -First 1).Version -replace '^.*(\d)\.(\d\d)(\d\d)$', '$1$2.$3'
# "dpkg" is the list of installed programs, whatever installed them.
Write-Json manifest.json @{ apps = @('desktop', 'terminal'); agent = "$agent"; 'gpu-driver' = "$driver"; dpkg = $has.programs; pip = $has.pip }

curl.exe --fail --silent --show-error --location --retry 3 --retry-all-errors --output "$work\trivy.zip" "https://github.com/aquasecurity/trivy/releases/download/v$version/trivy_${version}_windows-64bit.zip"
if ($LASTEXITCODE -or (Get-FileHash -Algorithm SHA256 "$work\trivy.zip").Hash -ne $sha256) { throw 'Trivy does not match its pinned SHA-256' }
Expand-Archive -Force "$work\trivy.zip" "$work\trivy"
function Invoke-Trivy {
    & "$work\trivy\trivy.exe" rootfs --quiet --disable-telemetry --skip-version-check --cache-dir "$work\trivy\cache" @args $Folder
    if ($LASTEXITCODE) { throw "trivy ended with $LASTEXITCODE" }
}
Invoke-Trivy --scanners vuln --format json --output "$work\scan.json"
Invoke-Trivy --format cyclonedx --output "$work\sbom.cdx.json"
