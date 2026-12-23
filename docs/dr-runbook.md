# Disaster recovery runbook

For when the site Iglu runs on is lost: the Proxmox cluster, the Iglu servers, or both (spec
§15.3). It brings Iglu back at a second site and restores the igloos there from their backups.

If only one thing failed, use the shorter way: a node ([Cluster](admin/cluster.md)), an Iglu server
([High availability](admin/high-availability.md)), or the database
([Restore](admin/platform-backups.md#restore)).

## What comes back

| | How much is lost |
|---|---|
| People, policies, igloo records, the audit log | What the second site's Postgres had not received yet, normally seconds to 5 minutes |
| Igloos with a backup schedule | Everything since their newest backup that reached the second site, and all their save points |
| Igloos with `backup.schedule` `off` | **Everything on their disk.** Only their record is left |
| Archived igloos | Nothing, if the archive storage is synced too |
| Quarantined igloos | Their disk stays at the old site, as evidence. Their forensic bundles come back with that folder |

Admin → Backups says beforehand which igloos have no recent backup, and how the measured loss
compares with the targets `dr.rpo_hours` and `dr.rto_hours`.

## Before you need it

Prepare the second site and keep it ready. Without these, recovery takes days instead of hours.

- **A Proxmox cluster** with room for the igloos that must run, set up as in
  [Proxmox](admin/proxmox.md) and [Igloo network](admin/network.md) with its own igloo gateway. Use the
  **same igloo subnet, bridge name and Iglu address** (`network.igloo_subnet`, `network.igloo_bridge`,
  `network.iglu_internal_ip`) as at the first site: igloos and templates have the address built in.
  Keep the range `cluster.pve_vmid_range` free of anything else, because an igloo comes back under
  the container id it had. Give the nodes the labels that placement uses, and install
  [`iglu-hostd`](admin/iglu-hostd.md) on them with certificates from the same CA.
- **A Proxmox Backup Server** that receives the first one's backups, added to that cluster as a storage
  **with the same encryption key**: [A second site](admin/platform-backups.md#a-second-site).
- **An API token** for that cluster. Pass the backup storage as the fourth and the fifth argument,
  because Proxmox shows a backup whose container does not exist only to a token with
  `Datastore.Allocate`:

  ```sh
  scripts/create-proxmox-role.sh iglu local-zfs vmbr1 pbs-dr pbs-dr
  ```

- **Postgres** that follows the first site's: [A second site](admin/platform-backups.md#a-second-site).
- **A host for Iglu** with the release binaries of the version in use, the server's environment file
  and certificates, and the same address on the igloo subnet as a server of the first site.
  In its environment file, change `IGLU_DATABASE_URL`, `IGLU_PVE_TOKEN_SECRET` and
  `IGLU_HOSTD_NODES` to this site's. `IGLU_ENC_KEYS` and `IGLU_BASE_URL` stay the same.
- **Storage that is encrypted** like the first site's: [Encryption at rest](admin/storage-encryption.md).
- **Copies of the folders** in [What to back up](admin/platform-backups.md#what-to-back-up), and of
  `runtimes.store_dir`.
- **A template** built on that cluster ([Building a template](admin/templates.md#building-a-template)),
  with the `iglu-admin template register` command and the enrolment key it printed kept safe. Igloos
  that come back do not need one; new igloos do.
- **The keys** in [Key custody](admin/platform-backups.md#key-custody), held by people who can reach them
  when the first site is down.

## 1. Shut the first site off, and stand Iglu up

1. Decide who leads the recovery, and write down the time. Tell people through the
   [status page's static copy](admin/status-page.md): `iglu-admin status post` works while Iglu is
   down.
2. **Make sure that the first site stays off**, even if its power or network comes back: stop its Iglu
   servers and igloos, or cut its network and remove its address from the load balancer. An igloo that
   runs at both sites uses its owner's credentials twice, and two Iglu servers with one set of keys
   both believe that they are the real one.
3. On the second site's host, install the binaries and the environment file as in
   [Installing](admin/installing.md#with-systemd). **Do not start `iglu-server` yet.**

The steps below run `iglu-admin` on that host, with the environment file loaded:

```sh
set -a; . /etc/iglu/iglu.env; set +a
```

## 2. Bring the database back

With a standby at this site, promote it:

```sh
sudo -u postgres psql -c 'SELECT pg_promote()'
```

Without one, restore the newest base backup and replay the archive, to the last moment or to one
before the damage if it was done by a person: [Restore](admin/platform-backups.md#restore), steps 2 to
4, without starting Iglu.

Then look:

```sh
iglu-admin dr check
iglu-admin verify-audit
```

`dr check` prints one line per thing, `ok` or `PROBLEM`, and changes nothing. The time of the last audit
event tells how much the database lost. Proxmox is a problem still: the database knows the first
site's cluster. If everything here is in order, go to step 4.

## 3. Only if the database cannot be recovered

Start with an empty database and import the newest configuration bundle.

```sh
iglu-admin dr bundle /srv/iglu/config-backups
```

names the newest bundle in the folder that is whole, when it was made and which key signed it. Start
`iglu-server` on an empty database, sign in as a bootstrap admin, and import the bundle as in
[Restore the configuration](admin/platform-backups.md#restore-the-configuration).

A bundle has settings, policies, groups and the igloos' settings. It has no sign-ins, audit log or
link between an igloo and its backups, so **step 5 cannot restore igloos after it**. Their owners build
new ones from the saved settings, and you give them their files by hand: restore a backup on a node
(`pct restore <a free id> <backup> --storage local-zfs`), find whose it is by its name
(`iglu-<igloo's name>`), and copy `/home/dev/work` out of it.

## 4. Point Iglu at this site's cluster

```sh
iglu-admin dr point \
  cluster.pve_url=https://pve-dr1.firm.example:8006 \
  cluster.pve_token_id=iglu@pve!iglu \
  cluster.pve_storage=local-zfs \
  backup.storage=pbs-dr
```

Name every setting that differs here; `cluster.pve_ca_file`, `cluster.pve_pool` and
`saving.archive_storage` are the other likely ones. The command connects first and stores nothing
unless the cluster answers and has the storages. It takes the settings of **Cluster, backup & DR**
and the archive storage, except those that need a second approver, which two admins change in the web
UI later. The `PVE_*` variables do not do this: they count only at the very first start.

If encrypted storage is required (`storage.require_encrypted`), Iglu starts only after a check has found
this site's storages and folders encrypted. Run `scripts/check-storage-encryption.sh` on each node, naming
the storages, and on this host, naming Iglu's folders, and give each result to
`iglu-admin storage import-check` ([The check](admin/storage-encryption.md#the-check)). Checks of the first
site do not count here.

Run `iglu-admin dr check` again. It now also lists the igloos that can come back, and those that cannot,
with the reason.

## 5. Bring the igloos back

```sh
iglu-admin dr restore
```

It prints every igloo with the age of its backup, in the order they come back, and asks before it does
anything. Igloos of the groups in `capacity.priority_groups` are first, then the most recently used.

- Igloos that ran start by themselves. The others wait in the [archive](admin/archive.md) until their
  owners press **Resume**. `--all` starts every one.
- Now start `iglu-server`. It restores the igloos in that order as [capacity](admin/capacity.md) allows,
  each onto the node that placement picks, with a new firewall and new agent credentials. Admin →
  Igloos shows the ones that wait and why.
- One that finds no room waits for seven days, then its owner has to resume it.
- If a restore fails, the igloo goes back to the archive with the reason, its backups are kept, and
  **Resume** tries again.
- An igloo comes back only from a backup of its own. If the reason says that the backup is of another
  igloo, the igloo was deleted after the time your database is from, and its container id was given away:
  delete it again.
- Owners are told which backup their igloo came back from. The audit log has `igloo.site_recovery` for
  each.

Igloos whose backups arrive later come back the same way: stop `iglu-server`, run the command again,
start it. It leaves alone what is back already. `--first 20` takes only the first 20 of the list, for a
cluster that has little room at the start.

## 6. Open it to people

1. Check `https://<this host>/readyz`, sign in, and open an igloo that came back.
2. Point the DNS names of Iglu, the [workspace domain](admin/workspaces.md) and the
   [sites domain](admin/hosting.md) at this site.
3. Register the template (`iglu-admin template register`) and mark it current in Admin → Templates, so
   that new igloos can be built.
4. In Admin → Settings → Network & egress, correct what differs here, such as the address igloos leave
   by (`network.egress_snat_ip`), and tell the owners of outside services that allow only the old
   address.
5. Turn on what protects this site from now on: igloo backups run by themselves, but WAL archiving, the
   base backup and the configuration bundle's folder need the setup of [Platform
   backups](admin/platform-backups.md).
6. Tell people it is open, and that igloos without a backup are gone. Those show **container missing**;
   their owners delete them.
7. When no igloo waits in the archive any more, take the token's extra right on the backup storage away:
   `pveum acl delete /storage/pbs-dr --users iglu@pve --roles IgluArchive`.

An archive that an igloo rests in is kept for `saving.archive_retention_days`, counted from the day of
the recovery.

## Rehearse it

Do it once when the second site is ready, then every year, and after changes to either site. Write the
times down: `dr.rto_hours` should be what it really takes.

1. Restore a **copy** of the database at the second site, on another Postgres than the standby.
2. Keep the rehearsal apart: put a host there with no route to people, the first site or outside
   services, and set `IGLU_BASE_URL` to a test name. The copy holds real credentials.
3. Run steps 2, 4 and 5 against the copy, with `iglu-admin dr restore --first 5` to bring back the first
   five igloos only.
4. Open an igloo and look at its files.
5. Afterwards delete the restored containers on that cluster, the copy of the database, and the backup
   jobs named `iglu-…`. When it counts, Iglu would take a container left there for the igloo itself,
   with its old files.

The weekly [restore drill](admin/backups.md#restore-drills) checks single backups at the first site. It
does not check the second.

## Going back

The way back is the same runbook with the sites swapped, on a day you choose, so that nothing is lost.

1. Sync the backups and Postgres from the second site to the first.
2. **On the first site's cluster, delete the igloos' old containers**, those tagged `iglu`. Iglu takes a
   container with an igloo's id and tag for that igloo, so an old one left there would come back with
   the work it had on the day of the disaster. `iglu-admin dr point` warns when it finds some.
3. Announce the time. Save and stop every igloo ([Operations](admin/operations.md)), run the backup jobs
   once in Proxmox (**Datacenter → Backup → Run now**), and wait for the sync.
4. Stop `iglu-server`, then follow steps 2, 4, 5 and 6 at the first site. Everything was saved, so use
   `iglu-admin dr restore --all`, or let owners resume theirs. If you used an emergency stop to save them,
   lift its freeze, which holds them back.
