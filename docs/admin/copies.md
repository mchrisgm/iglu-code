# Copying igloos

This guide is about **Duplicate**: a second igloo with the files of the first.

## Who may

The owner's policies say, in **Duplicate igloos** (`features.duplicate`):

| Level | What it means |
|---|---|
| `off` (the default) | Nobody duplicates the igloo, admins included |
| `admin_only` | People with `igloos.control` (admin and helpdesk) who may act on that igloo. They give a reason and need a sign-in from the last few minutes, and the owner is told |
| `approval` | Its owner, with a yes each time. The [download approvers](downloads.md) of the owner's groups decide. A yes is good for one copy within 7 days. Admins can too, as above |

The levels are read when someone asks, so a change of policy counts at once for igloos that exist.

The approver sees the request and its reason under **Approvals**. A copy takes nothing out of Iglu,
but it does give the person a second igloo with the same files, so think of what a second igloo may
reach that the first may not.

## What the copy is

- It belongs to the owner of the original, whoever makes it.
- It has all files, the home folder and installed tools included, of the igloo as it is now or of one of its
  save points.
- It starts with the settings of the original. What the owner may no longer have is cut back, and the
  dialog says which settings those are. Its disk cannot be smaller than the original's.
- It gets its own address, agent identity and secrets. Nothing that identifies the original to Iglu
  stays in it. In Windows the copy still has the original's computer name when it first starts, and its own
  from the next start on.
- It has no data sources unless the owner picks them again and may still use them. It has no shares and no
  hosted sites. Jobs come along only when asked, and are turned off.
- It counts against the owner's limits and waits for capacity like any new igloo.

What someone saved in the home folder comes along too: keys they made themselves, or a password in a
notebook. Iglu cannot know what those are.

## What happens to the original

- **A stopped or saved igloo** is copied as it is. It cannot be started until the copy is made.
- **A running igloo** is copied from a snapshot. Its programs go on, but it shows as **Saving**: its workspace
  opens no new pages until the copy is made, and an emergency stop that saves waits for the copy. Cutting its
  network works at once. The copy is as after a power cut, so a database may need to repair itself.
  The owner can choose to stop it for the copy instead.
- **A running [virtual machine](vm-igloos.md)** is copied without a snapshot, as Proxmox copies its disk while it
  runs. The copy has its files and none of its running programs. A save point of a virtual machine can be copied
  on LVM-thin and Ceph storage. ZFS cannot do that, so on ZFS the dialog offers only the igloo as it is now.
- **An igloo that runs with network drives** is always stopped for the copy and started again after, because
  Proxmox does not clone a container that has folders of its node mounted. For the same reason a save point
  that was taken with drives connected cannot be copied.
- An igloo in quarantine or in the archive, one cut off from the network by an emergency stop, a practice igloo,
  and one that is busy with something else cannot be copied.

The original needs an agent that notices it was copied (protocol 1, see
[Which versions work together](../compatibility.md)). Iglu refuses to copy an igloo with an older one: move it
to a newer template version first. A save point from before the igloo got its newer agent still has the old one,
so its copy does not connect and ends in **Error**.

## Records

`duplicate.request`, `duplicate.approve` and `duplicate.reject` are the approval. `igloo.duplicate` is on the
original and names the copy, `igloo.create` is on the copy and names the original, and `igloo.copy` says when
Iglu began to copy the disk ([audit events](../audit-events.md)).
