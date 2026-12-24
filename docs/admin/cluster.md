# Cluster

Iglu runs igloos on a Proxmox cluster of any size (spec §15.3). Admin → **Cluster**
lists every node the capacity sampler finds in `/cluster/resources`, read every minute,
for anyone with `ops.live.view`.

Each node shows:

- **State:** `Active` takes new igloos. `Draining` and `Maintenance` are set by draining
  a node. `Offline` means the node has not been seen online for 2 minutes; Iglu does not
  store it, so a node that comes back is active again at the next reading.
- **Load:** the cores and memory its running igloos have been given, against its size,
  and how many igloos it holds.
- **Labels**, set by an admin with `cluster.manage` (**Edit labels**). They
  are lowercase letters, digits and dashes, such as `windows` or `fast-disk`, at
  most 20 a node. Placement matches them against what a template asks for.
- **GPUs:** how many NVIDIA cards `iglu-hostd` found there.
- **Storage:** the Proxmox storages the node has.

Changing labels is recorded as `cluster.node.change`. It does not go through change
approval: labels say where igloos may run, and give nobody access.

**GPUs**, below the nodes, lists each graphics card with its use, its state and the igloos that hold
it. [Graphics cards](gpu.md) says how to choose what each is for.

## Storage and network

The [README](../../README.md#storage-options) compares Ceph RBD, NFS and local ZFS. For
a subnet that reaches every node and a gateway that survives losing one, see [More than
one node](network.md#more-than-one-node).

## Draining a node

Before patching or repairing a host, an admin with `cluster.manage` presses **Drain** on
its row and gives a reason (spec §15.3). It needs a sign-in from the last few minutes, and
is recorded as `cluster.node.drain`.

- The node takes no new igloos from that moment: placement skips anything not `active`.
- Stopped and saved igloos move to other nodes straight away, one at a time
  (`pct migrate`; on shared storage only the configuration moves, on local storage
  Proxmox copies the disk).
- Owners of running igloos are told at once (`igloo.host_maintenance`, which cannot be
  muted). 10 minutes later each running igloo stops, moves and starts again on another
  node, so its agent comes back with fresh secrets as at any start. **Move running
  igloos now** skips the 10 minutes, for a host that is failing.
- A running [virtual machine](vm-igloos.md) moves while its programs run (`qm migrate --online`). When
  Proxmox cannot do that, it stops, moves and starts like a container.
- Before an igloo with a network drive moves, the new node's `iglu-hostd` mounts the
  drive. If it cannot, another node is tried. If none can, the igloo stays where it is,
  the row shows why, and the drain tries again.
- Each igloo shows as **Moving** while it goes, and its timeline says where it went.
- The row shows how many igloos are left, when running ones start moving, and why one
  cannot go anywhere (no other node has room or the labels it needs). The others move
  meanwhile.
  The page refreshes every 5 seconds while a node drains.
- A quarantined igloo that is still running holds the drain, and the row says
  so: security presses **Shut down** on it in Operations → Quarantine. A stopped one
  moves like any other and stays quarantined, with its network cut and save points.
- Once nothing is left to move the node is in **Maintenance**. Igloos in error stay where
  they are: they are not running.

**Return to service** (also step-up, recorded as `cluster.node.return`) makes a draining
or maintenance node active again. Igloos already moved stay where they are.

### Kernel-patching runbook

1. In Admin → Cluster, **Drain** the node with a reason such as "Kernel 6.8.12-4".
2. Wait until it shows **Maintenance**. Fix anything its row says is holding it up, such
   as giving another node room.
3. On the node, as root: `scripts/patch-node.sh`. It refuses while any container or VM
   there is running, then runs `apt-get update` and `apt-get dist-upgrade` and reboots.
4. When the node is back and shows online, press **Return to service**.
5. Repeat node by node. With fewer free nodes than igloos need, drains wait with the
   reason shown rather than overfilling the rest.

## When a node fails

A node not seen online for 2 minutes shows as **Offline**, takes no igloos, and its igloos
show **Host unavailable** to their owners, with a note that changes since the last save
point may be lost. Their status stays the last one Iglu knew.

**Recover igloos** on the node's row (`cluster.manage`, a recent sign-in and a reason)
lists its igloos. First check at the server or its management board that the node is
**powered off**, and tick that box: a node that is only cut off from the network still
runs its igloos, and two copies of one igloo would damage its disk. Then recover one
igloo, or **Recover all** (recorded as `cluster.node.recover`; each igloo as
`igloo.recover`).

For each igloo, placement picks another node and that node's iglu-hostd takes the
container over by moving its configuration in `/etc/pve`, Proxmox's documented recovery
for a failed node. iglu-hostd refuses unless its own part of the cluster has quorum and
the cluster sees the failed node offline.

An igloo recovered from a backup is started. One that was not running (stopped, saved or
in error) is recovered that way only while there is capacity for it; until then it is
refused, and **Recover all** tries it again. A freeze, a suspended owner or a blocked
template refuses a recovery that would start the igloo, as it refuses a start.

A quarantined igloo is recovered from shared storage only, is not started, and stays
quarantined. On the node's own storage it waits for the node, so no backup replaces the
evidence.

- **Shared storage:** the disk is as it was when the node failed. A running igloo starts
  again; a stopped or saved one stays so.
- **The node's own storage:** the disk went with the node, so the igloo's newest backup is
  restored and it enrols again. An igloo with no backup cannot be recovered and waits
  for its node; the row says so.

Whatever was only in memory, or written after the backup, is lost. Recover all works one
igloo at a time and stops if the node comes back. One that fails is passed over and tried
again after ten minutes. Recovery needs iglu-hostd on the nodes (`IGLU_HOSTD_NODES`).

### Automatic recovery

With **Recover igloos automatically** (`ha.auto_recover`) on and the igloo storage shared,
Iglu makes each igloo a Proxmox HA resource (`ct:<vmid>`, comment `iglu`). When a node
fails, Proxmox fences it and restarts its running igloos on other nodes, usually within a
few minutes; Iglu notices where they went and the timeline says "moved by Proxmox".
Manual Recover is refused for these igloos. Igloos on a node's own storage still need
manual Recover.

Proxmox picks the node without knowing Iglu's placement rules. Iglu checks its choice
within 30 seconds: an igloo with network drives is started again once iglu-hostd has
mounted them on the new node, and the admins get a notice when the node cannot mount them,
or lacks a label, a GPU or the room Iglu would have asked for. Correct the node, or stop
the igloo and start it again, and Iglu picks its node.

Before turning it on:

1. Set up Proxmox HA: a cluster of three or more nodes and working fencing (the hardware
   watchdog). See the Proxmox VE "High Availability" chapter.
2. Give the API token the HA privileges: run `IGLU_HA=1 scripts/create-proxmox-role.sh` with
   your usual arguments. This adds `Sys.Audit` and `Sys.Console` on `/`, not propagated,
   which lets the token put any guest under HA.

Turning the setting off removes Iglu's own HA resources; resources you added yourself are
never touched. Proxmox decides when to restart, so there is no delay setting.

## Placement

Every new igloo, start and resume picks a node (spec §15.3), in the same step that
checks capacity, so two requests cannot both take a node's last room.

1. **Hard filters.** The node is active and online, carries every label the template
   asks for (`template register --node-labels`), is not labelled `no-vms` if the igloo is a
   [virtual machine](vm-igloos.md), has [the GPUs](gpu.md) the igloo asks for free, with the driver its template needs,
   has the igloo storage (`cluster.pve_storage`), and has room for the igloo within the
   overcommit ratios (`capacity.cpu_overcommit`, `capacity.mem_overcommit`) on its own.
2. **Scoring.** The lowest share of the node committed once the igloo is on it, then the
   fewest of the owner's igloos (spreading one person's igloos), then the node already
   holding the disk.

On local storage the node holding the disk keeps the igloo whenever it passes the
filters, because moving copies the whole disk. On shared storage (Ceph RBD, or any
storage Proxmox marks shared) igloos go wherever scores best, and moving only moves the
configuration.

A new igloo is cloned on its template's node and then moved to the chosen one; a backup
restored as a new igloo goes straight there. A stopped or saved igloo whose chosen node
is not the one it is on is moved before it starts (`pct migrate`, or `qm migrate`). The choice and its
reasons, and every move, appear on the igloo's timeline: "Placed on pve2: 40% committed
after placing it, 1 of the owner's igloos there; skipped pve1 (draining)".

When no node passes, the request waits in the capacity queue with the reason, such as
"Waiting for a node that can take it: pve1 (no gpu label)", and starts when a node can
take it, or gives up when its wait runs out. Until the sampler has read the cluster,
nothing is placed and igloos stay on their template's node.

An igloo with network drives attached (SMB or NFS, spec §8.5) goes only to a node with an
iglu-hostd (`IGLU_HOSTD_NODES`), since that is what mounts them. Its drives are mounted
on the new node before its container starts there, as at any start.

`shortcut:` a brand-new igloo's data is attached just after it is placed, so the drive
filter applies from its first start on.
