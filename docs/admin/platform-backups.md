# Platform backups

[Igloo backups](backups.md) cover igloos. This page covers Iglu itself (spec §15.3).
Iglu takes none of these backups for you, apart from the configuration bundle.

## What to back up

| What | Where it is | How |
|---|---|---|
| Iglu's database: accounts, policies, igloo records, audit log, published site snapshots, download request records, sealed secrets | Postgres | WAL archiving and a nightly base backup, below |
| The signed configuration bundle | The folder in `configio.backup_path` | Iglu writes it nightly once the folder is set ([Nightly backups](config-export.md#nightly-backups)); put the folder on encrypted storage on another machine |
| Forensic bundles | `IGLU_FORENSIC_EXPORT_PATH` | Copy with the firm's file backup; they are evidence |
| Recorded Windows desktops | The folder `recordings` in `desktop.shared_path` | Copy with the firm's file backup, encrypted, and delete copies as old as `privacy.retention_recordings_days` |
| The server's environment and certificates | The Iglu host | Copy with the firm's configuration backup |

Language versions in `runtimes.store_dir` can be imported again; copy the folder to be quicker.
Files waiting in the download staging folder are short-lived and are left out; their
records are in the database. Credentials people keep for one session only are in an
unlogged table, so no backup holds them.

## Postgres

Turn on continuous archiving, so the database can be restored to any point in time. With a
managed Postgres, turn on its point-in-time recovery instead. On your own server, in
`postgresql.conf`, with an archive on another machine:

```ini
wal_level = replica
archive_mode = on
archive_command = 'test ! -f /mnt/pg-archive/%f && cp %p /mnt/pg-archive/%f'
archive_timeout = 300
```

Restart Postgres, then take a base backup every night, such as from cron:

```sh
pg_basebackup -d "$PGBACKUP_URL" -D "/mnt/pg-base/$(date +%F)" -Ft -z -X stream
```

The role in `PGBACKUP_URL` needs `REPLICATION`. Keep the archive back to your oldest base
backup, and encrypt both where they are stored.

### All of Iglu in one file

`iglu-admin backup FILE` writes the database, `IGLU_ENC_KEYS` and the values that only the environment has,
such as client secrets, into one file. A passphrase, which it reads from stdin, encrypts it. A
new installation takes that file in the browser, on its first page
([Restore from a backup](home.md#restore-from-a-backup)). It suits a move to another server, or a copy
before a risky change. It holds one moment, so it does not replace the archive above, and none of the folders in the
table is in it. Whoever has the file and the passphrase has every secret of Iglu.

### Restore

1. Stop every `iglu-server`.
2. Unpack the newest base backup from before the moment you want into an empty data
   directory (`base.tar.gz` there, `pg_wal.tar.gz` into its `pg_wal`).
3. In `postgresql.conf` set
   `restore_command = 'cp /mnt/pg-archive/%f %p'` and, to stop at a moment,
   `recovery_target_time = '2026-12-17 09:00:00+00'` with
   `recovery_target_action = 'promote'`. Create an empty file `recovery.signal` in the
   data directory.
4. Start Postgres, check the log says recovery ended, then start Iglu with the **same**
   `IGLU_ENC_KEYS`.
5. Check it: `iglu-admin verify-audit` should find the audit chain whole, and
   `https://<your Iglu address>/readyz` should answer 200. Igloos made after the moment you
   restored to are still on the cluster but unknown to Iglu: `iglu-admin orphans` lists them.

Try a restore on a spare machine when you set this up and after each Postgres upgrade.

## A second site

Optional. It lets you bring Iglu back when the whole site is lost: the [disaster recovery
runbook](../dr-runbook.md) says how, and what else the second site needs.

### Igloo backups

Let a Proxmox Backup Server at the second site fetch the first one's backups. It should pull, so that
nobody who takes over the first site can delete the copies. On the second one:

```sh
proxmox-backup-manager remote create site1 --host pbs1.firm.example --userid sync@pbs \
  --password '<password>' --fingerprint <fingerprint of site 1>
proxmox-backup-manager sync-job create site1-igloos --remote site1 --remote-store igloos \
  --store igloos --schedule hourly --owner iglu@pbs
```

- `sync@pbs` exists on the first server and may only read that datastore (`DatastoreReader`).
- `--owner` is the account that the second site's Proxmox cluster signs in to this server with. Only the
  owner of a backup can restore it, and new backups of the same igloo must join it.
- Leave `--remove-vanished` off: with it, a backup deleted at the first site goes here too. Limit what
  is kept with a prune job on this server instead. The backups of an igloo that was deleted at the first
  site then stay here until you remove its group, so do that when someone asks for their data to be
  erased.
- Do the same for the datastore or namespace of the [archive](archive.md).

In the second site's cluster, add this server as a storage **with the same client-side encryption key**;
the backups cannot be read with another:

```sh
pvesm add pbs pbs-dr --server <this server> --datastore igloos --username iglu@pbs \
  --password '<password>' --fingerprint <fingerprint> --encryption-key <key file>
```

Take the key file from where you [keep a copy](encryption-keys.md#the-backup-encryption-key). Then check
that `pvesm list pbs-dr` shows the igloos' backups with the container ids and times they have at the
first site.

### Postgres

Either way below works; the first loses less and is ready sooner.

- **A standby that follows over the network.** On the second site's Postgres host, with an empty data
  directory and a slot, so that the first site keeps what the standby has not received:

  ```sh
  pg_basebackup -d "$PGBACKUP_URL" -D "$PGDATA" -R -X stream -C -S iglu_dr
  ```

  Start Postgres there. Leave it out of `synchronous_standby_names`, or a slow line between the sites slows
  Iglu down; with Patroni, make it a [standby
  cluster](https://patroni.readthedocs.io/en/latest/standby_cluster.html). While it is down the first
  site keeps the WAL: set `max_slot_wal_keep_size` so that this cannot fill its disk.
- **Shipping the archive.** Copy the WAL archive and the base backups to the second site, at least every 5
  minutes, and [restore](#restore) from them there.

Check every month that it still follows: `SELECT now() - pg_last_xact_replay_timestamp()` on the standby,
or the age of the newest file in the copied archive.

## Restore the configuration

The database restore above brings the configuration back with everything else. Use the
nightly bundle instead to put configuration back without rolling the database back (a
bad change, a lost object), or to set up a new Iglu when the database cannot be
recovered. It holds configuration only: no accounts' sessions, audit log, igloo disks or
secret values.

1. Take the newest `iglu-config-*.zip` from before the problem out of the backup folder.
2. In Iglu, open Admin → Settings → **Configuration export & import**, and upload it
   under **Import**. A bundle from a rebuilt Iglu shows as signed by someone else: accept
   it only if you took the file from your own backup folder.
3. Fill in what the dry run asks for (people, groups, redacted settings), choose
   **overwrite** to put changed objects back, and tick mirror mode only to delete what
   the bundle does not have.
4. Propose the import; a second admin approves it ([Import](config-export.md#the-admin-page)).

## Key custody

Keep these outside the cluster and apart from the database backups. Write down who holds
each and where. The [key register](../../README.md#key-register) has every other key too.

| Key | What is lost without it | Keep |
|---|---|---|
| `IGLU_ENC_KEYS`, or the file `/var/lib/iglu/enc-keys` after a first start in the browser ([Encryption keys](encryption-keys.md)) | Every sealed secret: sign-ins, the internal CA key, agent tokens | The firm's vault, with every key still listed |
| Configuration and forensic signing key ([Configuration export](config-export.md#the-signing-key)) | New bundles are signed by a new key | In the secrets store if `configio.signing_key_ref` is set; otherwise sealed in the database, so covered by both rows above |
| Backup encryption key ([Encryption keys](encryption-keys.md#the-backup-encryption-key)) | Every igloo backup | The firm's vault and an offline copy |
| Disk keys of ZFS and LUKS ([Encryption at rest](storage-encryption.md#where-the-key-is)) | Everything on those disks | The firm's vault |
| `iglu-hostd` CA (`ca.key`, from `scripts/install-hostd.sh`) | Certificates for new nodes; make a new CA and reinstall | Offline |
