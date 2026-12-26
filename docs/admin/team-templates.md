# Team templates

Somebody who set up a useful igloo can save it as a **team template**, and colleagues make their igloos
from it. Iglu cleans a copy of the igloo, makes a Proxmox template of it, scans it and asks the
owners of the groups it is shared with.

## Who may

Nobody can until a policy says so, under **Team templates**:

| Setting | What it does |
|---|---|
| **Publish team templates** (`templates.publish_team`) | `off` (the default), `owner_approval`, or `auto`: published at once, unless the scan failed or found a critical vulnerability that has a fix. Then the owners decide after all |
| **Team templates** (`templates.max_team_templates`) | How many a person may have. The default is 0, so set it too. Versions of one template count once |
| **Team template naming rules** (`templates.naming_rule`) | The [naming rules](projects.md) a name must follow, those that apply to templates |
| **Tutorials before publishing** (`templates.require_tutorials`) | [Tutorials](tutorials.md) to pass first. The built-in one is `team-template` |

A group can have a limit of its own, for all its members together, under [Quotas](groups.md#quotas).
It counts the templates that belong to the group and to the groups below it.

## How one is made

The igloo's owner stops or saves it and chooses **Save as team template** under **More**. They name the
template and say which of their groups it belongs to and which others may use it. The built-in group
**Everyone** is not offered. An
[information barrier](barriers.md) between the groups, or between one of them and the author, refuses it.

1. Iglu copies the igloo's disk to a new container or virtual machine. The igloo itself is not changed, but it cannot
   start until the copy is made. An igloo that was started again since the request is not copied: the
   publishing fails and says so.
2. The copy starts with a firewall that lets it reach Iglu alone. Its agent removes what is personal
   and the igloo's own identity, and gets an enrolment key for the template.
3. Iglu copies the clean copy once more and makes that a Proxmox template. What was deleted stays
   readable in the free space of a disk, so the first copy is thrown away.
4. The node's [`iglu-hostd`](iglu-hostd.md) lists the packages and scans them. In a Windows igloo the copy lists its
   own programs before it is packed, and the node compares that list with the known vulnerabilities.
5. An owner of **each** group approves or denies it, under **Approvals** or **Team templates**. Nobody
   answers for a template of their own. When nobody else owns a group, someone with
   `catalog.templates.manage` answers for it.

An unanswered one is withdrawn after 30 days. The author can withdraw it before. A
[quarantine](operations.md) of the igloo ends it at once. If an Iglu server
stops in the middle, the work begins again, three times at most. If it stops during the first copy, the igloo
shows an error after about 20 minutes: its owner chooses **Retry** on its card and publishes again.

## What is removed

| Kind | Examples |
|---|---|
| History | Shell, Python, R, database and editor history |
| Keys and sign-ins | `~/.ssh`, git's stored credentials and identity, `~/.aws`, `~/.azure`, `~/.kube`, `~/.docker`, `.netrc`, `.pgpass`, `.npmrc`, `.Renviron`, the GitHub command, AI assistants |
| Settings of the person | Dotfiles and the links into them, VS Code's settings and state, and what an editor on the person's own computer keeps in the igloo |
| Iglu's own | Secrets, the agent's token and certificate, the internal CA (replaced with the current one), data connections, sites, SSH keys, scheduled commands |
| Temporary files | `/tmp`, `/var/tmp`, `~/.cache`, the system journal |
| Containers | Everything that Docker or Podman keeps: images, containers and volumes. Counted with the temporary files |
| Work | `/home/dev/work`, and clones elsewhere in the home folder. Tools that install themselves as a clone below a hidden folder, such as pyenv, stay |

**In a Windows igloo** the user's account goes too, with its whole folder and its part of the registry. The next igloo has an account of its own.
What colleagues can use is put aside first, and the new account gets it:

| Stays | Goes |
|---|---|
| Programs installed for everybody, and everything outside the user's folder | Documents, Desktop, Downloads, Pictures, OneDrive and Windows' other folders for a person's files, also when the author keeps the work folder |
| Programs and packages that the user installed for themselves: `AppData\Local\Programs`, winget, R's libraries, Miniconda, pipx, npm, pnpm, uv's Pythons and tools, `pip install --user`, Jupyter kernels, Office add-ins, PowerShell modules, the Start menu | The rest of `AppData`: the settings, sign-ins, caches and recent files of every program |
| The user's list of folders for programs (`Path`) | Their other variables, and settings of programs in the registry |

Then Sysprep makes that Windows ready for new igloos, as when its template was built. Before and after that the agent writes over the free space of the disk, and on Windows 11 also over the
space that Windows keeps for updates. Windows' event logs start empty. This takes from some minutes to two hours, depending on how large and how fast the disk is. Pieces of up to about 64 KB can stay where other files
have an unused end. Programs do not show them, but somebody with administrator rights in an igloo made from the template could read them from the disk.

The author can keep the work folder. Its clones then lose their remotes, their settings and their logs,
but keep their whole history. While firm data is attached to the igloo, the work folder cannot be kept, because
igloos made from the template would hold what was copied out of the data without its rules.

**What Iglu cannot know:** a password in a script, or a key that an install script put somewhere else. The dialog
says so to the author. Approvers see the igloo's name, how many files of each kind were removed, the packages
that differ from the official template, and the scan. They do not see file names or contents.

An author who has `sudo` can prepare an igloo so that it misleads the agent that cleans it. Give
`templates.publish_team` and `sudo` together only to people you would trust with a template. The
second copy, the scan and the approval do not depend on the igloo's own programs.

## Using one

Team templates have their own part in the new igloo dialog, with the author, the group and the official
version each is based on. Someone can use one when they are in a group it is shared with **and** their
`igloos.allowed_templates` has the official template it came from. Naming a team template in that setting gives
nobody anything.

A barrier between a person and the groups its authors were in hides the template, also from an
owner of the group, and an approved crossing does not open it. While it waits for approval, an owner
across a barrier does not see it either. If the group has no other owner, someone with `catalog.templates.manage` answers.

An igloo needs at least the template's disk size. Data rules that name templates do not count a team template as the
official one it came from, so such a rule does not give it the data.

## Looking after them

The **Team templates** page shows people what is shared with them. The owners of the group a template belongs
to look after it there, and people with `catalog.templates.manage` look after all of them, there and
under **Admin → Templates**. The template belongs to the group, so it stays when its author leaves.

- **A new version** is made from another igloo. It keeps the name and the groups, and every group's
  owner approves it again. Versions are numbered 1, 2, 3. A deleted one's number is not used again.
- **Deprecate, make current and block** work as for [official templates](templates.md#current-deprecated-and-blocked).
  Only an admin can lift a block.
- **Edit** changes the name and the description and stops sharing with a group. Sharing with one more group needs a new
  template, because its owners have not seen this one.
- **Delete** removes a version. Igloos made from it stay. Its container goes once no igloo is being made from it.
  Such an igloo can no longer be duplicated, handed over or restored as a new igloo. An
  admin's delete goes through [change approval](change-approval.md) where that is on.

**When an official version is blocked,** every team template made from it is deprecated, and its authors and
owners are told to make it again from a current version. It cannot be made current while its base is blocked.
Freezing an official template, or stopping its igloos, includes the team templates that came from it.

**Every night** each version that is not blocked is scanned again. A finding at the level of `templates.vuln_block_severity` that has
a fix deprecates it, as for an official template.

**Access reviews** ask the owners of the group whether each team template should stay. Removing one there
deletes all of its versions.

**The disk is billed to the group**, at the price for igloo disks, from the day it is published until its container is gone
([usage](usage.md)). It does not count towards the group's pooled disk limit.

Team templates are not in a [configuration export](config-export.md): they are disks. Their policies are.

## What you need

- A scanner on every node that has igloos: `trivy` or `grype`, and `syft` if you want its list of
  parts. Without a scanner a template still waits for its owners, who are told that nobody scanned it.
- `iglu-hostd` of this release ([Upgrading](upgrading.md#iglu-hostd)).
- The Iglu token's rights from `scripts/create-proxmox-role.sh`. Copies are made in
  `cluster.pve_pool`, on `cluster.pve_storage`, and each needs the igloo's whole disk twice while it is made.
- For a Windows igloo, a Windows template built with this release or a later one. An igloo from an older one is refused, and so is a Linux virtual machine igloo.

## When something fails

| What you see | What it means |
|---|---|
| "The copy's agent did not answer" | The agent in the igloo does not run any more. Start the igloo to see, or move it to a newer template version |
| "The Iglu agent in this igloo is too old" | It comes from before copies could connect ([Which versions work together](../compatibility.md)). Move the igloo to a newer template version first |
| "Waiting for the template, which is being scanned or backed up" on a new igloo | Proxmox has the template locked. The igloo goes on by itself |
| "~/… is a link, so Iglu cannot clean what it leads to" | The author makes it a real folder in the igloo and publishes again |
| "The node's iglu-hostd could not scan it" | `journalctl -u iglu-hostd` on that node says why |
| "its template is too old" | The igloo's Windows template was built before this was possible. Build it again, and make the igloo anew from the new version |
| "Windows could not be made ready for new igloos" | Sysprep refused, and the message ends with what it wrote. Often an update waits for a restart. The author restarts the igloo and publishes again. With `0xc004d307` in it, the igloo's template was built from an evaluation copy of Windows, whose activation can be reset once, and the template's own build did that. Build the template from your firm's own image |
| "guest … is not in the pool" | Something else has that number, so Iglu left it alone. Look at it in Proxmox |

The server logs `team_template.started`, `team_template.published`, `team_template.failed` and `team_template.removed`. The audit log
has everything from the request to the deletion ([audit events](../audit-events.md)).

![A team template waiting for its approval](../screenshots/team-template-approval-desktop.png)
