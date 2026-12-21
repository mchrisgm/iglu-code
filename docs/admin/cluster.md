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
- **Labels and GPUs**, set by an admin with `cluster.manage` (**Edit labels**). Labels
  are lowercase letters, digits and dashes, such as `gpu`, `windows` or `fast-disk`, at
  most 20 a node. Placement matches them against what a template asks for.
- **Storage:** the Proxmox storages the node has.

Changing labels is recorded as `cluster.node.change`. It does not go through change
approval: labels say where igloos may run, and give nobody access.

`shortcut:` the GPU count is entered by hand until GPU pass-through reads the cluster's
PCI mappings (`/cluster/mapping/pci`).

## Placement

Every new igloo, start and resume picks a node (spec §15.3), in the same step that
checks capacity, so two requests cannot both take a node's last room.

1. **Hard filters.** The node is active and online, carries every label the template
   asks for (`template register --node-labels`), has a free GPU if the igloo needs one,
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
is not the one it is on is moved before it starts (`pct migrate`). The choice and its
reasons, and every move, appear on the igloo's timeline: "Placed on pve2: 40% committed
after placing it, 1 of the owner's igloos there; skipped pve1 (draining)".

When no node passes, the request waits in the capacity queue with the reason, such as
"Waiting for a node that can take it: pve1 (no gpu label)", and starts when a node can
take it, or gives up when its wait runs out. Until the sampler has read the cluster,
nothing is placed and igloos stay on their template's node.

`shortcut:` "can mount this igloo's drives" is not yet a filter: attached drives arrive
with data sources (STATUS P1 row 6), which adds it.
