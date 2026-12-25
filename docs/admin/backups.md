# Igloo backups

Iglu backs igloos up to the cluster's backup storage with Proxmox's own scheduled
backups (vzdump), and lets their owners restore one (spec §15.3). Save points live on the
igloo's own disk; a backup is a full copy on other storage, so it survives the loss of the
disk or the node.

## Turning it on

1. In Proxmox, add a storage that holds backups (`content` includes `backup`), such as a
   Proxmox Backup Server datastore, reachable from every node.
2. Use a Proxmox Backup Server storage with **client-side encryption** (spec §15.3): in
   Datacenter → Storage, open the PBS storage and, under **Encryption**, create or upload
   a key. Keep a copy of the key outside the cluster ([Encryption
   keys](encryption-keys.md#the-backup-encryption-key)): without it the backups cannot be
   read. **Admin → Encryption status** says whether it is on ([Encryption at
   rest](storage-encryption.md)).
3. Admin → Settings → **Cluster, backup & DR** → Igloo backups:

   | Setting | Default | What it does |
   |---|---|---|
   | `backup.storage` | empty | The Proxmox storage backups go to. Empty turns igloo backups off and removes Iglu's backup jobs. |
   | `backup.window` | `01:00-05:00` | The hours, in the Proxmox nodes' time, in which backups run. Igloos are spread over its hours so they do not all start at once. |

4. Give people a schedule through a policy (Admin → Policies): `backup.schedule` is
   `off`, `weekly` (Sunday) or `daily`, the most frequent of a person's groups winning, and
   `backup.retention` says how many daily, weekly and monthly backups are kept, each the
   largest of their groups.

Every 10 minutes Iglu writes the backup jobs in Proxmox (Datacenter → Backup) that match:
one job per schedule, hour of the window and retention, named like `iglu-daily-2-7-4-3`
(daily, hour 2, keeping 7 daily, 4 weekly and 3 monthly), holding the igloos that belong
there. It changes a job only when its contents change,
and deletes `iglu-*` jobs it no longer needs; it never touches other jobs. A new igloo
joins a job within 10 minutes. The API token needs the backup storage, and `Sys.Audit`
and `Sys.Modify` on `/` (not propagated) to list and change the jobs; `scripts/create-proxmox-role.sh` grants them when
given the backup storage ([Proxmox](proxmox.md#create-the-api-token)).

A backup is a copy of an igloo that stays. [The archive](archive.md) is where long saved igloos move to.

Listing, restoring and removing backups need `VM.Backup` on the igloos and
`Datastore.AllocateSpace` on the backup storage. Without `VM.Backup` Proxmox does not
refuse: it lists no backups, and **Admin → Backups** says so. A token made before the
script granted it needs the script run again, with the same arguments.

Jobs back up in `snapshot` mode, keep the retention as Proxmox prune settings (each
igloo keeps what its owner's policy says; one backup when none is set), and leave out
`/var/lib/iglu` and `/run/iglu`, which hold the agent's credentials. (Proxmox backs up a [virtual
machine](vm-igloos.md#what-else-is-different) whole, so those are in its backup.) Bind mounts, such as
network drives, are never in a backup. Quarantined and archived igloos are not backed up.

## Restoring

An owner, or anyone who may start the igloo, opens **Save points** on the igloo and picks
a backup under **Backups**:

- **Restore** replaces the igloo's disk with the backup. The save points on the disk go,
  and the dialog names them first. The igloo then starts and enrols again with a new
  agent token, because the agent's old credentials are not in the backup or no longer work. Refused
  while the igloo has forensic save points, is on legal hold or is cut off from the
  network. Restoring an igloo that
  is not running starts it, so it is refused, not queued, while there is no capacity for
  it in the team's quota or the cluster. Iglu waits up to four hours for a large disk. If the
  restore fails, the igloo ends in error: its card then has **Backups**, to try again with
  this backup or another.
- **Restore as a new igloo** makes a separate igloo from the backup, owned by the same
  person, with the same template version, settings and languages. Only the owner may, and
  it is checked as a new igloo: quotas, capacity and the template version (a blocked
  version is refused).

Both are recorded in the audit log: `igloo.restore_backup`, and `igloo.create` with
`restored_from`. The owner is told when their igloo was put back, and from which backup.

## Deleting an igloo

Deleting an igloo first removes every backup filed under its container id on
`backup.storage`, because Proxmox would keep them and Iglu gives the id to a later igloo.
If one cannot be removed (it is protected, or the storage is down), the delete fails and
the container is kept: remove the protection or bring the storage back, then delete again.
Backups on a storage that was `backup.storage` earlier are not removed. While a new igloo
made with **Restore as new igloo** is still waiting to be built from one of the backups,
the delete is refused (409 `in_use`), since that backup is all the new igloo has.

## Mock mode

`make demo` sets `backup.storage` to `pbs-mock` and gives the Dev-Standard policy daily
backups and Analyst-Notebook weekly ones. The fake cluster makes one verified backup of each igloo a
job names, dated the moment the job first names it, a few seconds after the igloo is built. **Run a drill now** on the
Backups page then restores one for real, on the fake cluster.

## Verify the backups

A backup that cannot be read back is no backup. On the Proxmox Backup Server, add a
**verify job** for the datastore (the datastore, then **Verify Jobs → Add**) on a weekly
schedule (spec §15.3). Iglu does not create it: its API token reaches Proxmox VE, not the
backup server. What the job finds comes back with the backup list: each backup on an
igloo's **Save points** tab says **Verified** or **Verification failed**, and says
nothing until a job has looked. Other kinds of storage cannot verify.

## The Backups page

**Admin → Backups** (`backups.manage`, the `admin` role) lists every igloo a backup job
may name, those with no backup in the last 48 hours first: the newest backup, how many are
kept, what they take (before deduplication), the owner's schedule and what a verify job
found. An igloo backed up weekly, or with backups off in its owner's policy, shows as
having no recent backup. Above the list are the recovery targets and the restore drills.

## Restore drills

A verify job reads a backup's data. A drill checks that an igloo comes back from it. Every week Iglu
picks three igloos at random that have a backup, and for each one in turn:

1. restores the newest backup into a new container or virtual machine in the resource pool `iglu-drill`, apart from the
   igloos, with 2 cores and 4 GB of memory;
2. takes off its network drives, devices and extra network cards, and closes its firewall so that
   it reaches Iglu and nothing else. If one of these stays, it is not started;
3. starts it, waits up to 10 minutes for its agent to enrol, and reads its work folder;
4. deletes it.

The igloos themselves are not touched, and the restored copy cannot use their credentials: a
container's backup leaves those out, and the agent in a copy of a virtual machine drops them. A backup deleted before its turn is passed over for another igloo's. When
the Iglu server stops during a drill, the next one to lead begins that backup again, up to three
times.

**Admin → Backups** lists the drills with what each backup gave and how long it took. **Run a drill
now** starts one at once. When a backup does not come back, or none could be listed when a drill was
due, the rule **Restore drill failed** ([Alerts](alerts.md)) tells the admins, and
`iglu_restore_drill_success` is 0 ([Metrics](metrics.md)). The audit log has `backup.drill.start` and
`backup.drill.finish`. Drills are kept for 400 days.

| Setting | Default | What it does |
|---|---|---|
| `dr.restore_drill` | `weekly` | How often a drill runs by itself: `weekly`, `monthly` or `off`. |
| `dr.drill_pool` | `iglu-drill` | The Proxmox resource pool drills restore into. It must not be the igloos' pool. `scripts/create-proxmox-role.sh` makes it ([Proxmox](proxmox.md#create-the-api-token)). |

A drill needs room for one small igloo on the igloos' storage. It is not counted against a
team's quota or the cluster's capacity.

## Recovery targets

Two targets say what a disaster may cost. **Change targets** on the Backups page, or Admin → Settings →
**Cluster, backup & DR** → Disaster recovery, sets them. The page compares each with what was measured:

| Target | Setting | Default | Measured |
|---|---|---|---|
| Recovery point: at most this many hours of work lost | `dr.rpo_hours` | 24 | The longest time any igloo with a backup schedule has gone without a new backup. |
| Recovery time: working again within this many hours | `dr.rto_hours` | 8 | The slowest restore of the last drill. |

The recovery time measured is that of one igloo. Bringing back a whole site takes longer: the
[disaster recovery runbook](../dr-runbook.md) has the steps and what to time.
