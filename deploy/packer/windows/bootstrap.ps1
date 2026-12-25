# The first thing that runs in the new Windows (spec §12.7), from the build's CD
# by autounattend.xml: Proxmox's drivers, and the way in for Packer, which
# seal.ps1 closes again.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
Start-Transcript -Path "$env:SystemRoot\Temp\iglu-bootstrap.log" | Out-Null

function Install-Package([string]$file) {
    $p = Start-Process -FilePath msiexec.exe -ArgumentList '/i', "`"$file`"", '/qn', '/norestart' -Wait -PassThru
    if ($p.ExitCode -notin 0, 3010) { throw "$file ended with $($p.ExitCode)" }
}

# Before there is a network: neither Windows Update nor the Store may start by
# itself. In an igloo, Iglu's maintenance installs the updates (spec §15.1).
$policies = 'HKLM:\SOFTWARE\Policies\Microsoft'
New-Item -Force "$policies\Windows\WindowsUpdate\AU", "$policies\WindowsStore" | Out-Null
Set-ItemProperty "$policies\Windows\WindowsUpdate\AU" NoAutoUpdate 1 -Type DWord
Set-ItemProperty "$policies\WindowsStore" AutoDownload 2 -Type DWord

$virtio = (Get-Volume | Where-Object FileSystemLabel -like 'virtio-win*').DriveLetter + ':'
Install-Package "$virtio\virtio-win-gt-x64.msi"

# Packer comes in over HTTPS as the Administrator, who gives the password by NTLM.
# In some languages that account has another name; its number always ends in 500.
Get-LocalUser | Where-Object { $_.SID -like '*-500' -and $_.Name -ne 'Administrator' } | Rename-LocalUser -NewName Administrator
$certificate = New-SelfSignedCertificate -DnsName iglu-build -CertStoreLocation Cert:\LocalMachine\My
Set-Service -Name WinRM -StartupType Automatic
Start-Service -Name WinRM
New-Item -Path WSMan:\localhost\Listener -Transport HTTPS -Address * -CertificateThumbPrint $certificate.Thumbprint -Force | Out-Null
New-NetFirewallRule -Name iglu-build -DisplayName 'Iglu template build' -Direction Inbound -Protocol TCP -LocalPort 5986 -Action Allow | Out-Null

# Last: Packer learns the VM's address from the guest agent, then comes in.
Install-Package "$virtio\guest-agent\qemu-ga-x86_64.msi"
