# Run by iglu-agent when it starts (spec §12.18): drive C: takes the room behind
# it, which is there when Iglu made the disk larger. The template has nothing
# else behind C:.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'  # else it is written to the errors, as XML
trap { [Console]::Error.WriteLine("$_"); exit 1 }
Update-HostStorageCache
$c = Get-Partition -DriveLetter C
$most = ($c | Get-PartitionSupportedSize).SizeMax
if ($most - $c.Size -gt 100MB) { $c | Resize-Partition -Size $most }
