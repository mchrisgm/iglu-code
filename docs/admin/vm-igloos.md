# Virtual machine igloos

An igloo is a container unless its template says otherwise. A virtual machine is a computer of its
own, with its own kernel. It is for work that a container cannot do:

- kernel modules, or settings of the kernel;
- Docker without the limits of running inside a container;
- a [graphics card](gpu.md) of its own;
- programs that must still run after **Finish** and **Resume**;
- code you want further away from the Proxmox node than a shared kernel allows.

It costs more. It takes longer to start and holds all its memory from the moment it starts. Containers
are right for most people.

This page covers Linux. [Windows igloos](windows-igloos.md) are virtual machines too, with a page of their own.

## Turn it on

1. **Give Iglu's token its new rights**, if you made it before Iglu had virtual machines. Run
   `scripts/create-proxmox-role.sh` again with [the arguments you used](proxmox.md#create-the-api-token).
2. **Build a template** with `iglu-admin template build --flavour linux-vm`
   ([Virtual machine templates](templates.md#virtual-machine-templates)).
3. **Allow it in a policy** for the people who need it:

   | Setting | Default | What it does |
   |---|---|---|
   | **Igloo kinds** (`workspace.kinds`) | Containers | Add **Linux virtual machine** |
   | **Allowed templates** (`igloos.allowed_templates`) | None | Add the template's id, such as `linux-vm` |
   | **Virtual machine sizes** (`workspace.vm_sizes`) | The container's limits | The largest virtual machine: processors, memory, disk. A part you leave out keeps the container's limit |
   | **Save running programs** (`saving.vm_ram_snapshots`) | Off | See [below](#saving-with-programs-running) |

4. **Label the nodes that cannot run them.** A node without hardware virtualisation gets the label
   `no-vms` in Admin → [Cluster](cluster.md#placement), and no virtual machine is placed there.
5. **Give the nodes the same processor type.** Templates are built for `x86-64-v2-AES`, which every
   server of the last ten years or so has. A node without it cannot start them.

People who may use both kinds choose one under **Kind** in the New igloo dialog. The templates, the
sizes and the drives they can pick follow that choice. An igloo keeps its kind: to change it, make a
new one.

## Saving with programs running

With **Save running programs** on, **Finish** also saves the igloo's memory. The card then says
**Saved with programs running**, and **Resume** goes on where the programs were. The same happens when
Iglu stops the igloo itself, for example when it is idle.

**Think before you turn it on.** The saved memory lies on the igloo storage until its save point goes. It
holds whatever the programs held, which includes secrets and data that Iglu otherwise keeps off the
disk. Encrypt that storage ([Encryption at rest](storage-encryption.md)), and leave the setting off
for people with data that must not be written down.

- Finish and Resume take longer the more memory the igloo has, and the save point takes about as
  much storage as its memory in use.
- Connections to other systems are cut. Programs see that as after a network failure.
- Resume starts the igloo afresh, with all its files, if the programs cannot go on: when its size was
  changed meanwhile, when a language version in it was blocked, when a later save point exists, or when
  the memory could not be saved or read.
- Other save points hold the disk alone. Going back to one that has programs starts them again, except
  on a stopped igloo, which stays stopped and has only its files afterwards.
- [Quarantine](operations.md#quarantine) never saves the memory.

## What else is different

**Address.** Iglu gives the machine its name, address and name server through cloud-init, on a small
drive that Proxmox makes. It then asks the guest agent whether the machine took that address, and
fails the build if not. The firewall, the igloo network and the proxy are [the same](network.md) as for
containers.

**Docker.** The **Docker** setting is about containers and does nothing here: whoever has
administrator rights in a virtual machine can install Docker. What they can reach from it is still
limited by the network, as for everything in the igloo.

**Network drives** (SMB) are mounted by the machine itself, at the same `/mnt/drives/<slug>`. It gets the
sign-in from Iglu when it mounts, and the igloo's firewall opens port 445 of that file server for it. Three
things follow:

- A drive with a **service account** is not attached while the person has administrator rights
  (`features.sudo`) or once had them, because an administrator of the machine could read the account's
  password. With each person's own sign-in there is no such limit.
- **NFS** is not offered: an NFS server believes what the machine says about who is asking.
- A drive attached to a running igloo appears within moments, without a restart.

A template built before Iglu had this lacks `cifs-utils`. Build it again. Until then the igloo's Data section says
that the drive could not be mounted. Databases, object storage and APIs work as in a container.

**Draining a node** moves a running virtual machine while its programs run (`qm migrate --online`).
Proxmox cannot do that when its disk is on the node's own storage and has save points. Iglu then stops it,
moves it and starts it again, as it does with a container. Owners are told before either.

**Backups and the archive** hold the disk without the memory, so an igloo that comes back from one
starts afresh. A container's backup leaves out the agent's credentials. Proxmox cannot leave folders out
of a virtual machine's backup, so they are in it. They stop working when the igloo next starts,
and never work from another igloo. Encrypt the backups in any case ([Igloo backups](backups.md)).

**Duplicating, handing over and exporting** work as for containers, with these differences. A running virtual
machine is copied without a snapshot, and on ZFS its save points [cannot be copied](copies.md#what-happens-to-the-original).
Save points with running programs [do not go to a new owner](transfers.md#what-stays-on-the-disk). A whole
export holds the disk without the memory. A file you import must fit its template: a virtual machine needs a
template of virtual machines.

**Files of a stopped igloo.** Security's viewer opens a stopped container's disk on its node. For a
virtual machine it does not, because the node would have to trust a file system that somebody else
wrote. Use the forensic save point instead ([Quarantine](operations.md#quarantine)).

**The disk never shrinks.** An igloo's disk is at least as large as its template's.

## Agents from before this version

An igloo's tokens change at each start. Going back to a save point brings back older ones, so its
agent has to enrol once more. Agents do that from this version on. **Rebuild your templates**, for
containers too: an igloo with an older agent does not start after going back to a save point that was taken before its
last start. Agents that have been [updated](upgrading.md) are fine, except for save points that hold the older
agent.
