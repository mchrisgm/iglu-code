"$(whoami) $((Get-CimInstance Win32_OperatingSystem).Version) variant VARIANT"
Set-Location $PSScriptRoot
.\quickfill.exe VARIANT
