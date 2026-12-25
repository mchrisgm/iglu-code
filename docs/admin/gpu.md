# Graphics cards

Igloos can use the NVIDIA cards of your Proxmox nodes (spec §12.17). `iglu-hostd` finds the cards. You
choose what each is for, and policies say who may ask for which. An igloo holds a card only while it
runs, so ten people can take turns on two cards.

![The cards of a cluster](../screenshots/gpu-cluster-desktop.png)

## Three ways to use a card

| Use | Who gets it | What keeps igloos apart |
|---|---|---|
| **Shared by containers** | Several containers at once, 4 unless you change `gpu.shared_per_card` | Very little. They share the card's memory and its processors, and Iglu only [checks how much memory each uses](#sharing-a-card-fairly) |
| **Split into slices** | One container for each slice | The card itself (MIG): each slice has its own memory and cores. Only cards such as the A100 and H100 can do it |
| **Whole, for virtual machines** | One [Linux](vm-igloos.md) or [Windows](windows-igloos.md) virtual machine igloo | The virtual machine. The node has no part in it |

Use shared cards among people who may see each other's work. A fault in the driver, which all of them
reach, could open one container to another. Slices share that driver too. For code or data that must be kept
apart, give out whole cards.

**Which cards.** The templates need a card of the Turing generation (2018) or newer: older ones are
supported neither by NVIDIA's open kernel modules nor by CUDA 13, which the templates' PyTorch uses.
The Windows template has the driver for NVIDIA's professional cards: Tesla, RTX PRO and Quadro. For a GeForce card,
have [your own programs](windows-igloos.md#3-build-a-template) install NVIDIA's driver for it.

## Set it up

### 1. Prepare the nodes

Every node with a card needs [iglu-hostd](iglu-hostd.md) of this version.

**For containers** (shared cards and slices), install NVIDIA's driver on the node itself, version 580 or newer,
from [NVIDIA's repository for Debian](https://docs.nvidia.com/datacenter/tesla/driver-installation-guide/debian.html):
the packages `nvidia-driver-cuda`, `nvidia-kernel-open-dkms` and `nvidia-modprobe`, and the headers of
the node's kernel (`proxmox-default-headers`). `nvidia-smi` must list the card afterwards. **Use the same
version on every node**: a container's template is built for one version of the driver and runs with no other.

**For virtual machines**, the node must keep its own driver off the card. Turn the IOMMU on
([Proxmox: PCI passthrough](https://pve.proxmox.com/pve-docs/chapter-qm.html#qm_pci_passthrough)), then bind
every part of the card to `vfio-pci`, by its address, and restart the node:

```sh
apt install driverctl
driverctl set-override 0000:d8:00.0 vfio-pci
driverctl set-override 0000:d8:00.1 vfio-pci   # its sound device, if it has one
```

Iglu does not do that for you. Taking the driver off a card in use can hang a node.

Then give Iglu's token the right to copy and restore machines that have a card: run
`IGLU_GPU=1 scripts/create-proxmox-role.sh` with [the arguments you used](proxmox.md#create-the-api-token).

### 2. Choose what each card is for

A new card shows up in Admin → **Cluster** within a minute, as **Not used**. **Change use** needs
`cluster.manage` and is recorded as `cluster.gpu.change`. A card that igloos hold keeps its use until
they stop.

For slices, choose their size too, in NVIDIA's names: `3g.20gb` is 3 parts of the card's cores and 20 GB. Iglu makes
as many of that size as fit, and makes them again when the node restarts, since the card forgets them. Some cards
can be split only after a restart of the node. The page says so, and Iglu goes on once you have restarted it.

If a card is **Not ready**, the line below it says why, also when `iglu-hostd` on its node does not answer. **Missing** means that the node answers and no
longer has the card.

### 3. Build a template

| Use of the card | Template |
|---|---|
| Shared, or slices | `scripts/build-template.sh gpu` on a node with the driver. It takes the version from that node; elsewhere, set `GPU_DRIVER` |
| Whole, in Linux | `iglu-admin template build --flavour gpu-vm` on the Iglu host. It brings a driver of its own |
| Whole, in Windows | `iglu-admin template build --flavour windows` with `--with nvidia` ([Windows igloos](windows-igloos.md#3-build-a-template)) |

The first two have what `python-data` has, and PyTorch with the CUDA runtime and cuDNN. PyTorch and the driver take
about 6 GB of the igloo's disk. [Templates](templates.md) has the rest.

### 4. Allow it in a policy

| Setting | What it does |
|---|---|
| **GPU** (`gpu.mode`) | The most an igloo may have: none, shared, a slice (`mig`), or a whole card (`dedicated`). Each includes the ones before it |
| **GPU models** (`gpu.models`) | Which models, as Admin → Cluster names them. `A100*` allows the card and all its slices |
| **GPUs per igloo** (`gpu.max_per_igloo`) | How many at once. They must all be on one node |
| **GPU hours per run** (`gpu.max_running_hours`) | How long an igloo may hold one, 0 for no limit. Iglu warns its owner 30 minutes before, then saves and stops it |
| **Allowed templates** (`igloos.allowed_templates`) | Add the template |

All of them are off or empty until you set them, and a grant of the mode without a model gives nothing. A whole card also needs
**Linux virtual machine** or **Windows virtual machine** in **Igloo kinds**. A team's [pooled quota](groups.md#quotas) can cap the GPUs of its running igloos
together, and [rates](usage.md) can put a price on each model. A shared card has a name of its own there:
`Tesla T4 (shared)`.

## What people see

The New igloo dialog offers the cards that the person may have and the chosen template can use, with
how many are free now. If all are in use, the igloo waits in the queue and says at which place. Starting or
resuming an igloo that has a GPU in its settings waits in the same way.

![Choosing a GPU](../screenshots/gpu-new-igloo-desktop.png)

The igloo's page and the [live console](live-console.md) show how busy the card is and how much of its memory is in use. For
a shared card that is the whole card, everyone's work included. `nvidia-smi` does not say how busy a slice is. A slice that no program has open shows 0%, and
one that a program has open shows only its memory.

## Sharing a card fairly

With 4 igloos to a card, each may use a quarter of its memory. Nothing in the card enforces that. Iglu
looks every minute at what each container really holds, tells the owner when one holds more than its share, and
saves and stops the igloo if it still does 10 minutes later. How much of the card's time each gets is up to the
card, which takes turns.

A lower `gpu.shared_per_card` leaves igloos that already run alone; it holds for the next ones.

## Changing the driver on the nodes

A container works only with the exact driver version that its template was built for. After a node gets another
version, igloos built for the old one cannot start there and wait with the reason, such as "GPU driver
580.196.11, not 580.105.08". So change all nodes together:

1. **[Drain](cluster.md#draining-a-node)** the nodes with cards. Igloos that find no free card on another node are
   stopped, and wait for one until step 4.
2. Update the driver, and restart the nodes.
3. Build and register the template again, under the same id. It is then a new version of it.
4. Return the nodes to service. New igloos work. Owners of old ones press **Move to new version** on the igloo's
   card, which [takes their work along](templates.md#move-to-new-template) and works for a stopped igloo as well.

Hold NVIDIA's packages on the nodes (`apt-mark hold`) so that a routine update does not start this for you. If
nodes must keep different versions, build one template for each and give them different ids, such as
`TEMPLATE_ID=gpu-590`.

Virtual machines have their own driver and do not depend on the node's.

## What is different for an igloo with a GPU

- **A virtual machine with a whole card** cannot move while it runs, nor be saved with its programs running,
  because nobody can copy the card's memory. When its node is drained it stops, moves and starts again.
- **A drain** does not wait for a free card. An igloo whose card no other node has free is stopped and moved, and
  starts once there is one.
- **Asking for another GPU** in an igloo's settings takes a restart. If none is free by then, the igloo waits, stopped.
- **Taking a GPU away in a policy** gives the owners of running igloos 30 minutes. Then Iglu saves and stops them. They start
  again with what the policy allows.
- **In Windows** the driver is in the template and starts by itself once an igloo has a card. The remote desktop then draws with the
  card, and programs can use Direct3D, OpenGL and CUDA. PyTorch and other CUDA programs are for the person to install.
  The project has no machine with such a card, so this has not been tried. Start one igloo yourself before you give it to people.
- **The owner of a virtual machine has all of the card**, and could change the software on it. If that worries you, give
  such cards to people you trust, and update the card's firmware yourself.
- **Save points, copies and backups** hold no card. A restored or copied igloo asks for one when it starts.
- **An idle GPU:** the [alert rule](alerts.md) *GPU idle while allocated* tells the owner, and later stops the igloo. It
  finds a slice only while no program has it open. A notebook that keeps one open and computes nothing goes unnoticed, so set
  **GPU hours per run** for people who may have slices.
