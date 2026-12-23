# Gives this machine, which the test before made into a Windows template, a
# cloud-init drive like Proxmox's, and has Cloudbase-Init take the name from it as
# at an igloo's first start. Nothing else that the drive asks for may happen.
$ErrorActionPreference = 'Stop'
$from = 'C:\iglu-test\drive'
New-Item -ItemType Directory -Force "$from\openstack\latest", "$from\openstack\content" | Out-Null
# As PVE::QemuServer::Cloudinit writes them for Windows.
Set-Content -Encoding Ascii "$from\openstack\latest\meta_data.json" '{"uuid":"0a4b","network_config":{"content_path":"/content/0000"}}'
Set-Content -Encoding Ascii "$from\openstack\content\0000" "auto eth0`niface eth0 inet static`n        address 10.77.0.21`n        netmask 255.255.255.0`n"
Set-Content -Encoding Ascii "$from\openstack\latest\user_data" @'
#cloud-config
hostname: iglu-emil-1
manage_etc_hosts: true
fqdn: iglu-emil-1.firm.example
chpasswd:
  expire: False
users:
  - default
runcmd:
  - 'cmd.exe /c echo ran > C:\iglu-test\ran.txt'
'@

Add-Type -TypeDefinition @'
using System; using System.IO; using System.Runtime.InteropServices.ComTypes;
public static class Iso {
    public static void Save(object image, string path, int size, int count) {
        var from = (IStream)image; var block = new byte[size];
        using (var to = File.Create(path)) for (var i = 0; i < count; i++) { from.Read(block, size, IntPtr.Zero); to.Write(block, 0, size); }
    }
}
'@
$fs = New-Object -ComObject IMAPI2FS.MsftFileSystemImage
$fs.VolumeName = 'config-2'
$fs.FileSystemsToCreate = 3 # ISO 9660 and Joliet
$fs.Root.AddTree($from, $false)
$image = $fs.CreateResultImage()
[Iso]::Save($image.ImageStream, 'C:\iglu-test\drive.iso', $image.BlockSize, $image.TotalBlocks)
Mount-DiskImage 'C:\iglu-test\drive.iso' | Out-Null

$cloudbase = 'C:\Program Files\Cloudbase Solutions\Cloudbase-Init'
& "$cloudbase\Python\Scripts\cloudbase-init.exe" --config-file "$cloudbase\conf\cloudbase-init-unattend.conf"
$ended = $LASTEXITCODE
Get-Content "$cloudbase\log\cloudbase-init-unattend.log"
$name = (Get-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Services\Tcpip\Parameters').'NV Hostname'
if ($ended -or $name -ne 'iglu-emil-1') { throw "it ended with $ended, and the next name is $name" }
if (Test-Path 'C:\iglu-test\ran.txt') { throw 'it ran a command of the drive' }
if ((Get-LocalUser).Name -contains 'cloudbase-init') { throw 'its installer left an account' }
