# Encryption at rest

A disk that is stolen, sent back under guarantee or thrown away should be unreadable. Iglu
encrypts the secrets in its database itself ([Encryption keys](encryption-keys.md)). The disks
under igloos, backups and Iglu's own folders are encrypted by Proxmox and Linux, and this page
says how. Iglu checks them every day and shows the result under **Admin → Encryption status**
(spec §18).

Encryption at rest protects disks that are not running. Whoever is root on a running node reads
everything on it.

## What Iglu checks

| What | Encrypted when |
|---|---|
| The storage igloos go on (`cluster.pve_storage`), on every node that has it | ZFS: the dataset has native encryption, and so has every dataset under it. LVM: every disk of the volume group is an open LUKS device |
| The backup storage (`backup.storage`) | Proxmox Backup Server: client-side encryption is on. A folder: its file system is encrypted |
| The [archive](archive.md) storage (`saving.archive_storage`) | The same as for the backup storage. An earlier one that still holds archives is not listed |
| The [export](exports.md) storage (`igloos.export_storage`) | The same as for the backup storage. An earlier one that still holds exports is not listed |
| Network drives on the nodes (`/srv/iglu/drives`) | The file system it is on is encrypted. The drives' files are on their own servers |
| Iglu's own folders: download staging, forensic bundles, configuration backups, the runtime store, the audit archive and the folder shared with guacd | Its file system is encrypted, on the host Iglu runs on |
| The connection to Postgres | It stays on the same machine, or uses `sslmode=verify-full` |

Btrfs, Ceph and network file systems cannot be checked from the machine that mounts them, and count
as not encrypted. That includes Ceph with encrypted OSDs: encrypted storage cannot be
required for igloos there. A result counts for 7 days.

Two things are not checked, so look after them yourself: the disk Postgres keeps its data on,
and the file copy of the audit log (`AUDIT_LOG_FILE`).

## Encrypt the igloo storage

Move the igloos off a node first ([drain](cluster.md)), and test the way it unlocks with a restart
before you put them back.

### Option A: ZFS native encryption

Encryption is chosen when a dataset is made. An existing one cannot be switched over, so make a
new one and move the disks to it.

```sh
install -d -m 0700 /etc/iglu-keys
dd if=/dev/urandom of=/etc/iglu-keys/igloos.key bs=32 count=1
chmod 0400 /etc/iglu-keys/igloos.key

zfs create -o encryption=aes-256-gcm -o keyformat=raw \
  -o keylocation=file:///etc/iglu-keys/igloos.key tank/igloos
pvesm add zfspool igloos --pool tank/igloos --content rootdir,images --sparse 1
```

Give each node its own key, and copy each key to the firm's vault before the first igloo goes on
it. Without the key the disks cannot be read by anyone.

ZFS does not load keys at boot by itself. This unit does:

```ini
# /etc/systemd/system/zfs-load-keys.service
[Unit]
Description=Load the keys of encrypted ZFS datasets
DefaultDependencies=no
After=zfs-import.target
Before=zfs-mount.service

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/usr/sbin/zfs load-key -a

[Install]
WantedBy=zfs-mount.service
```

Know this before you choose it:

- Proxmox VE calls native ZFS encryption
  [experimental](https://pve.proxmox.com/wiki/ZFS_on_Linux) (checked 2026-12-23). It lists storage
  replication (`pvesr`) as a problem with encrypted datasets, and checksum errors with snapshots,
  which is what [save points](../user-guide.md) are. Option B has neither.
- Try a move between two nodes before you rely on draining them.
- GRUB cannot boot from a pool that has encrypted datasets, so keep the system disk's pool apart.
- ZFS leaves names, sizes and properties of datasets readable. Those of igloos hold a number and
  nothing about people.

### Option B: LUKS2 under LVM-thin

LUKS encrypts whole disks, below everything Proxmox does with them, so snapshots and moves work as
they do without it. This erases the disk:

```sh
cryptsetup luksFormat --type luks2 /dev/disk/by-id/<disk>
cryptsetup open /dev/disk/by-id/<disk> igloos
pvcreate /dev/mapper/igloos
vgcreate igloos /dev/mapper/igloos
lvcreate --type thin-pool -l 95%FREE -n data igloos
pvesm add lvmthin igloos --vgname igloos --thinpool data --content rootdir,images
```

Add the disk to `/etc/crypttab`, so that it opens at boot, with the UUID from
`cryptsetup luksUUID`:

```text
igloos UUID=<uuid> /etc/iglu-keys/igloos.key luks,discard
```

`discard` lets the disk free unused blocks, and shows somebody who has the disk which blocks are in
use. Leave it out if that matters.

With more than one disk, encrypt each. The check looks at all of them.

### Where the key is

A key file on the node's system disk protects igloo disks that leave the node, and does nothing when
the whole node is stolen. For that, bind the key to the node's TPM or to a server on the network with
Clevis:

- **LUKS:** `clevis luks bind -d /dev/disk/by-id/<disk> tpm2 '{"pcr_ids":"7"}'`, with
  `clevis-systemd` installed, and `none` instead of the key file in `/etc/crypttab`.
- **ZFS:** `clevis encrypt tpm2 '{"pcr_ids":"7"}' < igloos.key > /etc/iglu-keys/igloos.jwe`, then
  delete `igloos.key` from the node. Before `zfs load-key`, a second `ExecStart` line opens it into
  `/run`, which is memory: `/bin/sh -c 'umask 077; clevis decrypt < /etc/iglu-keys/igloos.jwe > /run/igloos.key'`.
  Set `keylocation=file:///run/igloos.key`.

Either way, keep the plain key, or a second LUKS passphrase, in the firm's vault. A new mainboard
or a firmware change can make the TPM refuse.

## Encrypt backups

Use Proxmox Backup Server with client-side encryption: each node encrypts a backup before it leaves,
so the backup server never sees what is in it. In Datacenter → Storage, open the storage and create
a key under **Encryption**. **Store the key outside the cluster**, since the cluster's copy is gone
when the cluster is, and no backup can be read without it ([Encryption
keys](encryption-keys.md#the-backup-encryption-key)).

Where backups are plain vzdump files instead, put them on an encrypted folder. A storage of type
`dir` is checked like any folder. One of type `nfs` or `cifs` always counts as not encrypted.

## Encrypt what Iglu keeps

On the host Iglu runs on, put `/var/lib/iglu` on a LUKS volume or an encrypted ZFS dataset, and all
its folders under it ([Installing](installing.md)). Do the same for Postgres's data and, when it is
another machine, use `sslmode=verify-full` with `sslrootcert` in `IGLU_DATABASE_URL`, so that Iglu
only talks to a server that proves its name.

If Iglu runs in a virtual machine or container on the cluster, encrypt inside it, or put its disk on
storage you have checked and check from the node.

Iglu writes a small file, `.iglu-volume`, into each of its folders. The check reads it back, which
proves that the folder it looked at is the one Iglu uses, also when the two machines call it by
different names. Leave the file where it is.

## The check

`scripts/check-storage-encryption.sh` does the looking, as root, on the machine that has the disk.
It changes nothing and prints JSON.

**Nodes with [iglu-hostd](iglu-hostd.md)** need nothing more. Iglu asks them every 24 hours
(`storage.check_every_hours`), and at once when you choose **Check now**.

**Nodes without it** run the script from cron and send the result over SSH. Give the node's root key
the forced command that [template scans](templates.md#nightly-rescan) use, which also takes this
report and nothing else. The name after the script is the node's own, as Proxmox has it, and a
report on any other node is refused. In `~iglu-scans/.ssh/authorized_keys` on the Iglu host:

```text
command="/opt/iglu/scripts/import-scan-ssh.sh pve1",restrict ssh-ed25519 AAAA... root@pve1
```

On the node:

```sh
# /etc/cron.d/iglu-storage-check
15 3 * * * root /opt/iglu/scripts/check-storage-encryption.sh --storage igloos --storage pbs --path /srv/iglu/drives | ssh -i /root/.ssh/iglu-scans iglu-scans@<iglu host> storage-check
```

**The host Iglu runs on** has no iglu-hostd, so it always needs this. Name every folder you set:

```sh
# /etc/cron.d/iglu-storage-check
15 3 * * * root set -a; . /etc/iglu/admin.env; /opt/iglu/scripts/check-storage-encryption.sh --path /var/lib/iglu/downloads --path /var/lib/iglu/forensics --path /var/lib/iglu/runtimes --path /var/lib/iglu/audit --path /var/lib/iglu/desktop | /usr/local/bin/iglu-admin storage import-check
```

**A folder on a file server** is checked on that server, with the path it has there. The
`.iglu-volume` file tells Iglu which folder it is.

The script also reads `PVE_STORAGE`, `PVE_ARCHIVE_STORAGE` and `ENCRYPTED_PATHS` (folders separated
by colons) from the environment when it gets no arguments.

`iglu-admin storage import-check` answers with what it stored, such as
`Stored the check of pve1: 2 of 3 encrypted.`, and names what is not. It exits with 0 when the report
was stored, whatever it says, and 1 when it could not be read.

## Require it

**Admin → Settings → Encryption & storage → Require encrypted storage** (`storage.require_encrypted`,
first set by `REQUIRE_ENCRYPTED_STORAGE`) needs a second person's approval. While it is on:

- A new igloo goes only on a node whose igloo storage was found encrypted in the last 7 days. With
  no such node it waits, and says why. The same holds for an igloo that moves.
- Igloos already on a node stay there and keep starting.
- Iglu does not start when the igloo storage was found encrypted on no node, when the backup or
  archive storage was not found encrypted on some node that has it, or when one of its own folders was
  not. A node that is off does not count, unless its last check found that storage open. Iglu asks the
  nodes once more first, then names what is missing in its log.
- Iglu refuses a setting that would keep it from starting next time, such as a staging folder
  that was never checked. To move a folder, create the new one and change the setting. Iglu refuses it
  and puts `.iglu-volume` in the folder. Run the check with the new path, then change the setting
  again.
- A new staging folder is used after a restart. Until then the card lists the old one too, and
  both are checked.
- The staging folder must be set. Without one, direct downloads pass through the system's temporary
  folder, which nobody checks.

Turn it on once **Encryption status** is green. If a check fails later, the card turns red after at most
7 days, and new igloos wait.

`IGLU_ALLOW_INSECURE_DEV` lets Iglu start anyway, with a warning. It is for development.

## When something is red

| It says | Do this |
|---|---|
| Not checked | No machine has reported on it. Run the script there. For Iglu's own folders, check the path in the cron job |
| Check is too old | The cron job or iglu-hostd has stopped. The date says since when |
| the volume group … is not there; if it is on LUKS, it may still be locked | The disk did not open at boot. Open it with `cryptsetup open`, then see why `/etc/crypttab` did not |
| Keys are not loaded | The ZFS dataset is encrypted, but its key is not in memory, so igloos there cannot start. `zfs load-key -a` |
| datasets under … that are not encrypted | Somebody made one with `encryption=off`. Move what is on it and remove it |
| client-side encryption is off | Add a key to the backup or archive storage. Backups made before stay readable without it, so delete them once new ones exist. An archive is its igloo's only copy: resume that igloo instead, and let it be archived again |
| Use sslmode=verify-full | Change `IGLU_DATABASE_URL`, and restart Iglu |

Each report that says something new is in the audit log as `storage.checked`.
