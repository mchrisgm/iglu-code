# The archive

A saved igloo keeps its whole disk on the cluster. The archive moves igloos that have been saved for a
while to cheaper storage: Iglu backs the igloo up there and removes its container. The owner still
sees it on their Dashboard, under **Archived**, and **Resume** brings it back.

## Turn it on

1. In Proxmox, add a storage that holds backups, best on a Proxmox Backup Server with client-side
   encryption, as for [igloo backups](backups.md#turning-it-on). Keep the key outside the cluster:
   an archive is the only copy of its igloo, and cannot be read without it.
2. Use that storage, or that Proxmox Backup Server namespace, **for archives only**. Once an igloo's
   container is gone, Proxmox shows its backup only to a token with `Datastore.Allocate`, and that
   privilege covers every backup on the storage.
3. Make it reachable from every node. From a storage that only one node has, an igloo can resume on
   that node alone.
4. Give Iglu's token the rights, with the storage as the fifth argument (leave the fourth empty when
   you do not use igloo backups):

   ```sh
   scripts/create-proxmox-role.sh iglu local-zfs vmbr1 pbs pbs-archive
   ```

5. In **Admin → Settings → Saving & archive**, set **Archive storage** (`saving.archive_storage`, or
   `PVE_ARCHIVE_STORAGE` at the first start). Empty, the default, archives nothing.

Policies decide how long:

| Setting | Default | What it does |
|---|---|---|
| **Archive after** (`saving.archive_after_days`) | 14 days | How long an igloo is saved before it moves. 0 is never |
| **Keep archives for** (`saving.archive_retention_days`) | 90 days | How long an archive is kept before it is deleted with its igloo. 0 is for ever |

## What happens to an igloo

1. **Three days before, its owner is told.** An archive holds the disk as it is. The igloo's save points
   and its scheduled backups go when it is archived, so an owner who wants one of those resumes the igloo
   first. With the archive just turned on, igloos that are already old enough still get their three
   days.
2. **Iglu backs it up and removes the container**, one igloo at a time. If anything fails before the
   backup is complete, the igloo stays saved and Iglu tries again a day later.
3. **It is archived.** It still counts toward **Igloos per person**, holds no memory, processor or
   cluster disk, and its [usage](usage.md) is what the archive takes.
4. **Resume restores it** into a new container, with its old address if nobody else has it. This takes
   minutes, and longer for a large disk. If it fails, the igloo stays archived, its card says why, and it is
   kept for at least three more days. When the igloo runs again its archive is deleted, and **Reset**
   goes back to the disk as it was resumed.
5. **Otherwise it is deleted** after **Keep archives for**. The owner is warned 14 days and 3 days before,
   and it is never deleted less than three days after the last warning.

A resume is a start like any other: it waits when there is no capacity, and it is refused when the
igloo's lifetime is over, its template is blocked past the grace period, or its owner is suspended.

These are never archived:

- an igloo on legal hold;
- one with forensic save points, or with a snapshot that somebody made in Proxmox;
- a practice igloo;
- one whose backup another igloo is about to be restored from.

An archived igloo's hosted sites stay reserved but do not wake it, and its [jobs](jobs.md) are skipped
with the reason. If you [quarantine](operations.md#quarantine) it, its archive is kept, and
releasing it makes it archived again.

## Legal hold

A [legal hold](operations.md#quarantine) stops an igloo from being archived, and stops an archive from
being deleted or expiring, for as long as it lasts. It keeps the archives of the owner's other igloos
that have jobs too, for the job history. The warnings start again when it is lifted. Only
admins see the **Legal hold** badge. An owner who tries to delete the igloo, reset it, or go back to a
save point or backup is told why they cannot. A hold cannot be put on an igloo that is already being
deleted.

To put people's igloos on hold from the start, name their groups in **Groups on legal hold**
(`saving.legal_hold_groups`). Members of the groups below them count too. It covers igloos made after
that; put the ones they already have on hold in the [live console](live-console.md).

## When something goes wrong

Admins get a notice, at most once a day for each igloo, when an igloo could not be archived or an archive
could not be removed. The notice has Proxmox's reason. The usual ones are a full or unreachable
storage, or a token without the rights above.

If you change **Archive storage**, archives already made stay on the old one and resume from there. Keep
it, and the token's rights on it, until the last one is gone.

Iglu names each archive in its notes in Proxmox (`Iglu archive of igloo <id>`). Do not prune that
storage with a retention of its own, and do not delete an archive there: it is the igloo.

**Admin → [Encryption status](storage-encryption.md)** shows whether this storage was found encrypted.

## In mock mode

The simulated cluster has the storage `pbs-archive`, and the demo has an igloo of Alice's that is already
archived. To move another one along without waiting, call `POST /api/mock/igloo-age` as its owner with
`{"igloo": "<id>", "days": 20}`: once for the warning, and again with 4 days to archive it.
