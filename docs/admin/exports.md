# Exporting and importing igloos

There are two exports (spec §25.3):

| | Work folder | Whole igloo |
|---|---|---|
| What it holds | The files under `/home/dev/work` | The igloo's whole disk |
| Who may | The owner after approval, helpdesk and admins | Admins only (`igloos.export_any`) |
| Where it goes | One `.tar.zst` file, downloaded once in the browser | A Proxmox storage of its own. It never passes through a browser |
| What it is good for | Taking work out of Iglu | Keeping an igloo, or making a new one from it for someone else |

To give a running igloo to a colleague, [transfer it](transfers.md): nothing leaves the cluster.

## Who may

The owner's policies say, in **Export igloos** (`features.export`):

| Level | Work folder | Whole igloo |
|---|---|---|
| `off` (the default) | Nobody, admins included | Nobody, admins included |
| `admin_only` | People with `igloos.support_access` (admin and helpdesk) who may act on that igloo | Admins |
| `approval` | Its owner, once the [download approvers](downloads.md) agree. Helpdesk and admins can too, as above | Admins |

Exporting counts as off unless plain downloads are `on` (`features.file_download`), for the owner and for
the igloo itself: who may not take out one file may not take out all of them.

Helpdesk and admins give a reason and need a sign-in from the last few minutes. The owner reads the reason
in a notice. An [information barrier](barriers.md) between them and the owner hides the igloo.

## The work folder

The owner chooses **More → Export** on the igloo's card. Staff open **Admin → Live**, choose the igloo and
then **Export**. The igloo has to run, because its agent sends the files.

`node_modules`, `.venv` and `__pycache__` are left out unless someone unticks them. They are large and can
be made again.

![Asking to export the work folder](../screenshots/export-ask-desktop.png)

### What is checked

Iglu checks every file on its way into the archive, with the rules of the owner's
[download approval](downloads.md):

- **Files of a blocked type, too large, or that Iglu cannot look into are left out.** They are listed with the
  reason, and the export goes on without them. `allowed_extensions` does not apply: a project holds types no one
  would list there.
- **A link is kept only when it points inside the work folder**, and approvers see where it points. One that goes up
  from where another link led is left out as well.
- **The scan** looks for secrets and the firm's DLP patterns in text. Its findings go to the approver; they do
  not stop the export.
- **The Git history** is in the export, as Git stores it. The scan does not read it, so a password that was
  committed once and removed later is not found. [Secret scanning](secret-scanning.md) looks for those before they
  are committed.

An export holds at most **Largest export of work files** (`downloads.export_max_gb`, 10 GB) before
compression, and at most 500,000 files, folders and links. A larger one fails and says so. An Iglu server makes two
at a time, and one at a time for each person who asks for their own.

### The approval

Approvers get the request once the archive is made. They see its size, what the scan found and the list of all
files with sizes and SHA-256, instead of a preview. An export is never approved by itself, however small it is.
After the last approval the requester has the **link lifetime** of the owner's policy to download it, once. What a
person with `igloos.support_access` exports is ready at once: their reason is the approval. Under **Approval** that
does not go for their own igloo, which someone else approves.

![The list of files an approver sees](../screenshots/export-approval-desktop.png)

The archive waits in the [download staging folder](downloads.md#set-it-up). Give that folder room for a few
exports of the largest size. Iglu deletes the archive after the download, when the link or the request expires,
and when the requester is suspended.

## Whole igloos

### Set up the storage

Exports go to a Proxmox storage of their own. The specification calls it `EXPORT_PATH`; Proxmox takes a plain path
only from `root`, which Iglu's token is not, so the path is added as a storage.

1. Mount an [encrypted](storage-encryption.md) file system on the nodes, for example at `/srv/iglu/exports`. A
   share that every node mounts at the same path is best, because an igloo can then be imported on any node.
2. Add it on any node, as root:

   ```sh
   pvesm add dir iglu-exports --path /srv/iglu/exports --content backup \
     --is_mountpoint yes --prune-backups keep-all=1 --shared 1
   ```

   Leave out `--shared 1` when each node has a disk of its own there. An export can then be imported only on the
   node that made it.
3. Give Iglu's token its rights, with the storage as the sixth argument. Repeat the others as you gave them, with
   `""` for one you don't use:

   ```sh
   scripts/create-proxmox-role.sh iglu local-zfs vmbr1 pbs pbs-archive iglu-exports
   ```

4. In **Admin → Settings → Files & downloads → Exports**, set **Export storage** (`igloos.export_storage`, or
   `PVE_EXPORT_STORAGE` at the first start). Empty, the default, there are no full exports or imports.
5. Try it before you rely on it: export a test igloo, import it for yourself and open the new igloo.

Use it for nothing else. Iglu refuses the storage of the igloo backups or the archive: backup jobs delete old
files there, and an import can use any file it finds. The token gets `Datastore.Allocate` on it, which covers every
backup there.

### Export

Open **Admin → Live**, choose the igloo, then **Export**, **Whole igloo**, and give a reason. A running igloo is
stopped while its disk is copied and then starts again, so nothing in it is half written. You get a notice when
the export is ready, and it is listed under **Admin → Exports**.

The file is a Proxmox backup with everything on the disk, the home folder included. It does not hold secrets
that Iglu delivers, network drives or save points. What someone keeps on the disk themselves, such as a key they
made, is in it. Iglu checks nothing in it, which is why only admins can make one. The file of a
[virtual machine](vm-igloos.md) also holds its agent's own credentials, which stop working when it next starts.

An igloo in quarantine or in the archive, one cut off from the network by an emergency stop, a practice igloo, and
one that is busy cannot be exported this way. If Iglu itself stops during an export, the igloo ends in **Error**.
Its owner chooses **Retry** and starts it again; nothing on its disk is lost.

### Import

**Import** under **Admin → Exports** makes a new igloo from a file, for a person you pick:

- Its settings are those of the exported igloo, cut back to what the new owner may have. It counts against their
  limits and waits for capacity like any new igloo.
- They must be allowed its template, and no information barrier may be between them and the igloo's earlier owner.
- It has an address, agent identity and secrets of its own. Data sources, shares, sites and jobs do not come
  along.
- The new owner and the earlier one are told, with your reason. The export stays, so you can import it again.

![Admin, Exports](../screenshots/admin-exports-desktop.png)

A file that this Iglu did not make, for example one copied over from another cluster, shows as **From elsewhere**. To
import it, say which template it was made from. Iglu starts nothing that has extra mounts, devices or network
cards, raw LXC options, a CPU weight, protection from deletion, or a larger disk than you allowed. A virtual machine may have only the options on a short
list, and only disks of its own. It does not judge what is on the disk, and that
runs as the new owner, so import only files whose origin you know.

The igloo needs an agent that notices it was copied (protocol 1, see
[Which versions work together](../compatibility.md)). Iglu refuses to export an igloo with an older one. An igloo
from elsewhere that has one does not connect and ends in **Error**.

### Keeping and deleting

An export stays until an admin deletes it, also when its igloo and its owner are gone. It holds that person's
data: while it exists, their [erasure](privacy.md#erasure-requests) waits. Delete exports you no longer need.

Iglu never deletes a file it did not make. When you change **Export storage**, exports already made stay where they
are and can still be imported or deleted, as long as the token keeps its rights there. Other files on the earlier
storage are no longer listed.

| It says | What to do |
|---|---|
| **File removed** | Somebody removed the file from the storage, or its node left the cluster. Delete the entry. Wipe the disks of a node you took out, as the file may still be there |
| **Can’t be read** | The node that has the file is off or cannot reach the storage. Try again when it is back. If you removed the storage from Proxmox, add it again first |
| **Failed** | The entry has Proxmox's reason. The usual ones are a full storage and a token without the rights above. Delete the entry: Proxmox may have finished the file after Iglu stopped, and it goes too |

## Records

`export.request`, `export.ready`, `export.failed`, `export.approve`, `export.reject` and `export.file` are about work
folders. `igloo.export`, `igloo.export_ready`, `igloo.export_failed` and `igloo.export_delete` are about whole
igloos, and an import is the `igloo.create` of the new igloo, which names the export
([audit events](../audit-events.md)).

## In mock mode

The simulated cluster has the storage `exports-mock` with one file from elsewhere on it. Sign in as Carol Clark to
export an igloo from **Admin → Live**, and as Zoe Zhang to ask for a work folder.
