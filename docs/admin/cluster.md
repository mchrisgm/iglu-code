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
