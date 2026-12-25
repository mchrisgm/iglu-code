# iglu-hostd, the helper on each Proxmox node

Igloos are unprivileged containers, so they cannot mount SMB or NFS drives
themselves. `iglu-hostd` runs as root on every Proxmox node and makes those mounts
for Iglu under `/srv/iglu/drives/`; Proxmox then bind-mounts them into igloos (spec
§8.5). It serves a fixed list of actions to Iglu alone, over mutual TLS, on the
node's management address, and logs every action to journald.

## Certificates

`iglu-hostd` has its own certificate authority. Only certificates it signed for
client use are let in, so a node's own certificate, or one from any other CA, is
refused in the TLS handshake.

On a trusted machine (not a node and not the Iglu server), make the CA and Iglu's
client certificate once, then a certificate for each node's management address:

```sh
scripts/install-hostd.sh ca ./hostd-pki
scripts/install-hostd.sh node ./hostd-pki pve1 10.0.10.11
scripts/install-hostd.sh node ./hostd-pki pve2 10.0.10.12
```

`ca.key` signs new certificates. Keep it offline, away from the nodes and the Iglu
server. `iglu.crt` and `iglu.key` are for the Iglu server; `ca.crt` lets it check the
nodes. Certificates last 825 days; make new ones the same way before they run out.

## Installing on a node

Copy `ca.crt`, `<node>.crt`, `<node>.key` and the `iglu-hostd` binary (from
`make build`, `bin/iglu-hostd`) to the node, then as root:

```sh
scripts/install-hostd.sh install ./hostd-pki pve1 10.0.10.11 ./iglu-hostd
```

This puts the certificates in `/etc/iglu-hostd/` (the key readable by root alone),
the binary in `/usr/local/sbin/`, creates `/srv/iglu/drives/`, and starts the
`iglu-hostd` systemd unit listening on `10.0.10.11:8790`.

- `-listen` must be the management address. A wildcard such as `:8790` is refused,
  because it would also listen on the igloo bridge.
- The unit has no `ProtectSystem` or `PrivateTmp`: those give the service its own
  mount namespace, and the host would not see the mounts it makes.
- The unit has `MemoryMax=4G`, so nothing it is asked to do can take the node's memory.
  On a node installed before this was added, run the install command again.
- Mount credentials live in `/run/iglu-hostd/creds/` (tmpfs, root only) and are
  dropped as soon as their mount is made.

Allow TCP 8790 from the Iglu servers to each node's management address in the
Proxmox [cluster firewall](network.md#turn-on-the-clusters-firewall-first), and from nowhere else.

## Connecting Iglu

Give the Iglu server the node addresses and its certificate:

```sh
IGLU_HOSTD_NODES=pve1=10.0.10.11,pve2=10.0.10.12
IGLU_HOSTD_CA=/etc/iglu/hostd/ca.crt
IGLU_HOSTD_CERT=/etc/iglu/hostd/iglu.crt
IGLU_HOSTD_KEY=/etc/iglu/hostd/iglu.key
```

Names are the Proxmox node names; addresses are the management IPs the node
certificates were made for. Iglu refuses to start if the certificates cannot
be read. With no nodes listed, drives cannot be attached, open data
connections are not ended when access goes, and docker in an igloo gets only `nesting=1`,
without the `keyctl=1` Proxmox says it needs. Mock mode uses an in-memory helper.

## Actions

| Action | What it does |
|---|---|
| `list_mounts` | Lists the mounts under `/srv/iglu/drives/` from the node's mount table, each marked `stale` when a file-system call on it fails or takes more than 5 seconds. A mount still hanging from an earlier call stays stale without being asked again. |
| `put_credential` | Stores a mount credentials file (at most 4 KiB) as `/run/iglu-hostd/creds/<id>`, mode 0600. The id is lower-case letters, digits and hyphens. The content is never logged. |
| `drop_credential` | Removes a credentials file; one already gone is fine. |
| `mount_source` | Mounts an SMB or NFS drive. Iglu names the source, mode (`ro` or `rw`), and for per-user mounts the igloo; iglu-hostd works out the path: `/srv/iglu/drives/shared/<source>/<mode>`, or `/srv/iglu/drives/igloo-<igloo>/<source>`. A drive already mounted there is left as it is. |
| `unmount_source` | Unmounts a drive and removes its empty mount point; one not mounted is fine. |
| `bind_drives` | Sets a container's drive mount points: `mpN: <drive path>,mp=/mnt/drives/<name>,ro=<1\|0>,backup=0,replicate=0` through `pct set`, one per drive Iglu names, at the first free `mpN`. Only mounted drives can be bound, and only mount points under `/mnt/drives/` are added or removed; every other mount point stays. Proxmox applies them at the container's next start. |
| `set_docker` | Gives a container the two feature flags docker needs (`pct set --features nesting=1,keyctl=1`), or removes its feature flags. Proxmox lets no API token change `keyctl`. Turning them on is refused unless the container is unprivileged and carries the tag `iglu`. Proxmox applies them at the next start. |
| `suspend_mount` | Closes one drive folder of a running container outside its hours window: through `pct exec`, as the container's own unprivileged root, it mounts an empty read-only tmpfs (`iglu-suspended`, mode 000) over `/mnt/drives/<name>`. A folder already closed is left as it is. |
| `resume_mount` | Opens it again by unmounting that tmpfs, and only that: if the folder's top mount is not `iglu-suspended`, nothing is unmounted. |
| `flow_counts` | Reads the igloo gateway's counted sets (`nft -j list set inet iglu_gateway data_up`, `data_down`, `data_new`) and returns, per igloo address, service address and port, the bytes each way and the connections so far. A node without the `iglu_gateway` table answers `gateway: false` and no counts. |
| `save_point_sizes` | Reads what each igloo's snapshots take on the node's ZFS storage (`zfs list -H -p -t filesystem,volume -o name,usedbysnapshots`) and returns the bytes per container or virtual machine id. A node without ZFS answers none. |
| `storage_encryption_check` | Runs `scripts/check-storage-encryption.sh`, which is built into iglu-hostd, for the Proxmox storages Iglu names and `/srv/iglu/drives`, and returns what it found ([Encryption at rest](storage-encryption.md)). Names are checked against Proxmox's own form first. It reads and changes nothing. |
| `conntrack_flush` | Ends the established flows from one igloo address to one target address, optionally only one TCP or UDP port, after Iglu removes the firewall rule that allowed them (§8.6). With no target, ends every flow the igloo started, for a network cut or a quarantine (§15.1). Nothing to end is fine. |
| `set_services` | Replaces the elements of the igloo gateway's `iglu_services` set (spec §7.2) with the IPv4 addresses and networks Iglu sends, in one nft transaction. Each element is parsed first; anything else, a network shorter than /8, loopback, link-local or multicast refuses the whole call. A node without the `iglu_gateway` table answers `gateway: false` and changes nothing. |
| `view_files` | Security's read-only file viewer of a stopped igloo (spec §15.2): `pct mount` of the container, one folder listing or the first 128 KiB of one file under `/home/dev` (opened so that no path or link can leave it), then `pct unmount`. Iglu asks only when the agent does not answer and Proxmox says the container is stopped, and never for a [virtual machine](vm-igloos.md#what-else-is-different). |
| `gpus` | Lists the node's NVIDIA cards ([Graphics cards](gpu.md)): address, model, memory, which driver holds each, how it is split, and how much memory each container holds. It reads sysfs and asks `nvidia-smi`. |
| `set_mig` | Splits a card into as many slices of one size as fit, or makes it whole again. Only sizes that the card names are taken, and NVIDIA refuses while something uses the card. |
| `set_gpus` | Gives a stopped igloo exactly the cards or slices Iglu names, and takes away any others. A container gets the device nodes (`pct set --devN`), a virtual machine a Proxmox PCI mapping that iglu-hostd makes (`qm set --hostpciN mapping=…`). Refused unless the guest carries the tag `iglu`, a container is unprivileged, and the node has the card and holds it with the right driver. |
| `scan_template` | Lists the Debian and Python packages of a [team template](team-templates.md) and scans it (spec §12.16): `pct mount`, then `trivy rootfs` or, without Trivy, `grype`, and `syft` for the list of parts if it is there, then `pct unmount`. The files are a person's, so each scanner runs as a `systemd-run` unit of its own that can write only `/var/cache/iglu-scan`, sees neither `/etc/pve` nor iglu-hostd's keys, and ends after a set time or when Iglu hangs up. Units and a mount that an earlier scan left behind are cleared first. They fetch their databases into that folder, through the proxy in iglu-hostd's environment if one is set. One scan runs at a time. |
| `adopt_guest` | Takes over a container or virtual machine from a failed node (spec §15.3): moves `/etc/pve/nodes/<from>/lxc/<vmid>.conf`, or the one in `qemu-server`, to this node's folder, Proxmox's manual recovery. Refused unless `/etc/pve/.members` shows this node's partition quorate and `<from>` a member that is offline; one already here is fine. Iglu asks only after an admin confirms the failed node is powered off. |

SMB mounts use `vers=` (3.1.1 unless the source allows an older SMB 3), `seal` when
asked and `sign` otherwise, `nodfs` unless the source follows DFS referrals, `ro` or
`rw`, the credentials file, `uid=101000,gid=101000` (the igloo's dev user through the
unprivileged offset), `file_mode=0640,dir_mode=0750` (`0660` and `0770` for rw) and
`nosuid,nodev,noexec`. NFS mounts use the source's `vers=` (4.1 or 4.2) and `sec=`
(`sys` or `krb5`, when set), `ro` or `rw`, and
`nosuid,nodev,noexec`. The credentials file is dropped as soon as the mount has been
tried, whether it worked or not. iglu-hostd refuses request fields it does not know. After an upgrade of Iglu each node gets the new
one while it is in maintenance ([Upgrading](upgrading.md#iglu-hostd)). The node needs `cifs-utils`, `nfs-common` and `conntrack`.

Every action is `POST /<action>` with a JSON body; unknown actions and unknown
fields are refused. Read what it did with `journalctl -u iglu-hostd`.
