# Platform backups

[Igloo backups](backups.md) cover igloos. This page covers Iglu itself (spec §15.3).
Iglu takes none of these backups for you, apart from the configuration bundle.

## What to back up

| What | Where it is | How |
|---|---|---|
| Iglu's database: accounts, policies, igloo records, audit log, published site snapshots, download request records, sealed secrets | Postgres | WAL archiving and a nightly base backup, below |
| The signed configuration bundle | The folder in `configio.backup_path` | Iglu writes it nightly once the folder is set ([Nightly backups](config-export.md#nightly-backups)); put the folder on encrypted storage on another machine |
| Forensic bundles | `IGLU_FORENSIC_EXPORT_PATH` | Copy with the firm's file backup; they are evidence |
| The server's environment and certificates | The Iglu host | Copy with the firm's configuration backup |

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
| `IGLU_ENC_KEYS` ([Encryption keys](encryption-keys.md)) | Every sealed secret: sign-ins, the internal CA key, agent tokens | The firm's vault, with every key still listed |
| Configuration and forensic signing key ([Configuration export](config-export.md#the-signing-key)) | New bundles are signed by a new key | In Key Vault if `configio.signing_key_ref` is set; otherwise sealed in the database, so covered by both rows above |
| Backup encryption key ([Encryption keys](encryption-keys.md#the-backup-encryption-key)) | Every igloo backup | The firm's vault and an offline copy |
| Disk keys of ZFS and LUKS ([Encryption at rest](storage-encryption.md#where-the-key-is)) | Everything on those disks | The firm's vault |
| `iglu-hostd` CA (`ca.key`, from `scripts/install-hostd.sh`) | Certificates for new nodes; make a new CA and reinstall | Offline |
