# Live collaboration

An igloo's owner can invite colleagues into it while it runs: to watch, or to work in it together. Guests use the
owner's workspace apps under their own names, for a limited time, and the owner sees who is there.

![A session on the igloo's page](../screenshots/collab-owner-desktop.png)

To let someone read files on their own, at any time, use [a share](sharing.md) instead.

## Turn it on

### 1. Allow it in a policy

Nobody can invite anyone until a [policy](policies.md) allows it. The fields are under **Igloos & resources → Collaboration**:

| Policy field | What it does | Where nothing is set |
|---|---|---|
| **Live collaboration** (`collab.collaboration`) | `watch`: guests look on. `pair`: guests may also work in the igloo | `off` |
| **Collaborate with** (`collab.audience`) | `same_group`: people in one of the owner's groups. `any_user`: everyone who uses Iglu | `same_group` |
| **Guest terminals** (`collab.pair_terminal`) | Whether guests who pair may run commands and code | No |
| **Longest session** (`collab.max_minutes`) | How long a session may last | 4 hours |
| **Tutorials before collaborating** (`collab.require_tutorials`) | What an owner must have passed before they invite anyone | None |

These are the owner's policies. A guest needs none of their own. The owner can also switch **Live collaboration** down or off in
the settings of one igloo.

Someone who is only in the group *Everyone* with the owner is not in the same group.
[Information barriers](barriers.md) hold on top: nobody is invited across one, and two guests with a barrier between them
are never in one session.

### 2. Run the collaboration server

VS Code needs a small server that passes messages between the editors. It is
[Open Collaboration Tools](https://www.open-collab.tools/), it runs beside Iglu, and nothing goes to a server outside
the firm. JupyterLab, the terminal, the file viewer and Windows desktops work without it.

1. Make a key and put it into the environment file of the Iglu servers, and of Compose:

   ```sh
   key=$(openssl rand -hex 32)
   echo "IGLU_COLLAB_KEY=$key" | sudo tee -a /etc/iglu/iglu.env /etc/iglu/compose.env >/dev/null
   ```

2. Start the server and restart Iglu:

   ```sh
   docker compose -f deploy/docker-compose.yml --env-file /etc/iglu/compose.env --profile collab up -d --build collab
   ```

   It listens on `127.0.0.1:8100` and keeps nothing on disk.

3. Set **Collaboration server** (`collab.server_url`, under Settings → Integrations) to `http://127.0.0.1:8100`.

Igloos reach the server through [Iglu's proxy](network.md), and only while someone is invited into the igloo. One with the network
mode `none` never reaches it, so VS Code is not offered to its guests.

With [several Iglu servers](high-availability.md), run one beside each and keep the same key and address. An igloo's
traffic, and so every editor in its session, goes through one Iglu server at a time. When another takes over, the editors join
again there. A guest of a Windows desktop sees it once they reach the same Iglu server as the owner; the page tries every few
seconds.

### 3. Build new template versions

Templates bring the VS Code extension and the version of JupyterLab's collaboration that Iglu knows.
[Build a new version](templates.md) and let people move to it. In an igloo from an older template, a guest's VS Code
stays empty.

### 4. Switch Landlock on, on every Proxmox node

Iglu locks a guest's VS Code in with Landlock, a part of the Linux kernel, and does not start it without. Proxmox VE has a
new enough one since 8.2 (Linux 6.7), but its kernel leaves Landlock off. On each node:

1. Run `cat /sys/kernel/security/lsm`. If `landlock` is in the list, the node is ready.
2. Add this to the [kernel command line](https://pve.proxmox.com/wiki/Host_Bootloader#sysboot_edit_kernel_cmdline), without
   leaving out a name that the list has, because `apparmor` is what separates containers from the node:

   ```text
   lsm=landlock,lockdown,yama,integrity,apparmor
   ```

   With GRUB it belongs in `GRUB_CMDLINE_LINUX_DEFAULT` in `/etc/default/grub`, then run `update-grub`. With systemd-boot it
   belongs at the end of the one line in `/etc/kernel/cmdline`, then run `proxmox-boot-tool refresh`.
3. [Move the igloos away](cluster.md), restart the node and look at the list again.

Virtual machine igloos have a kernel of their own and need none of this, only a template from after this release (step 3).

## What guests can do

| | Watch | Pair | Pair with **Guest terminals** |
|---|---|---|---|
| **VS Code** | See the owner's files and cursors | Edit with the owner | The same |
| **JupyterLab** | See notebooks and files | Edit them | Also run cells |
| **Terminal** | | | One of their own |
| **RStudio** | See the files | See the files | See the files |
| **Windows desktop** | See it | See it | Use its mouse and keyboard |

Where this may surprise people:

- **VS Code and the desktop show something only while the owner has them open too.** Guests see what the owner's window shows,
  and it goes on when the owner opens it again.
- **Running a cell needs Guest terminals**, because a notebook can run any command, as the owner. Guests without it get no
  kernel, and JupyterLab asks them once for each notebook: they choose **No Kernel**. They write, move and remove cells and
  remove results. They cannot put in results, trust a notebook or change its settings, because a result can hold a script that
  runs in the browser of everyone who has the notebook open. JupyterLab then says so and offers to reload the page.
- **RStudio is for one person.** Guests get the read-only file viewer in its place.
- **A guest with a slow connection can slow down the desktop** for the owner.
- **`.env` files and other names on the list Files never shared** (`sharing.deny_globs`) are hidden from guests. A guest with a
  terminal, or who runs cells, works as the igloo's user and can read them. So allow **Guest terminals** only where that is fine.

Guests work under the owner's settings. They get no other network and no other data, and cannot download, upload or open ports, not even
where the owner may.

## How a session runs

1. On the igloo's page, under **Working together**, the owner chooses **Invite to session**, then people, what they may do and for
   how long. A session has room for 10 guests.
2. Each guest gets a notice with a link, and finds the session under **Shared with me**. They **join**, or turn it down.
3. Every app shows who is in the session, to the owner and to the guests: "Session with: Anna (pair), Ben (watch)".
4. The owner can change what someone may do, remove them, or end the session, at once.

A session also ends when everyone's time is over, when nobody is left in it, and when the igloo stops. A guest who has nothing open for
10 minutes counts as gone and can come back until their time is over. If the policy no longer allows it or a barrier comes
between people, they are out within a minute.

What guests changed stays in the igloo. Changes in VS Code and JupyterLab are saved as the owner's files, and Git records the
owner as the author of commits.

### Invitations outside the owner's groups

With **Collaborate with** set to `any_user`, such an invitation can need an approval. Map **Collaboration invites** to your
[ticketing tool](ticketing.md#who-decides) and let the ticket decide. The owner then gives a reason, and the invitation waits. Without such a
mapping it goes out at once.

### Cutting a session short

- In the [live console](live-console.md), an igloo's drawer lists its guests. **Take out** removes one. It needs `igloos.control`.
- Stopping or quarantining the igloo ends the session for everybody.
- Suspending a person takes them out of every session.

## What is recorded

| Event | When |
|---|---|
| `collab.invite` | Someone is invited |
| `collab.request`, `collab.approve`, `collab.reject`, `collab.request_withdraw` | An invitation waits for its ticket, and what became of it |
| `collab.join`, `collab.leave`, `collab.remove`, `collab.end` | Guests come and go, with the reason, and the session ends |
| `collab.role` | The owner changes what a guest may do |
| `collab.view` | A guest opens a file in the read-only viewer |
| `igloo.open`, `igloo.app.session_start`, `igloo.app.session_end`, `desktop_session.*` | A guest opens an app or the desktop, under their own name |

Where [command audit](command-audit.md) is on, what a guest types in their terminal is recorded under the guest's name. The variable
`IGLU_SESSION_USER` holds their id in Iglu, for scripts that want to know. Cells that a guest runs are not recorded, as with the owner's.
The session itself is deleted when it ends: the audit log is the history.

## How guests are kept apart

- **VS Code.** Each guest has an editor of their own inside the igloo, as a user who can read nothing of it and reach nothing but the
  collaboration server. It shows what the owner's editor sends. The owner's editor checks each message: who sent it, whether they may change
  things, and that the path stays in the work folder and off the hidden list. The messages between editors are encrypted, so
  the server sees who is in a session, and not the files.
- **JupyterLab.** The igloo has one, and it runs as the owner. Iglu's proxy lets through only what a guest's role allows. It drops
  changes from people who watch, and gives nobody the terminals of JupyterLab. What someone who may not run cells changes in a
  notebook is tried out on a copy of it in the igloo first, and goes to the others only if it brings no results. Guests
  cannot open symbolic links there, which could lead out of the work folder.
- **Terminal.** Each guest has a process of their own. It runs as the igloo's user.
- **Desktop.** Guests join the owner's connection. Without a mouse or keyboard they send nothing.

## When something is wrong

| What people see | Look at |
|---|---|
| No **Invite to session** button | The owner's policy, or the igloo's own setting. The card says which |
| VS Code is missing among a guest's apps | `collab.server_url` and `IGLU_COLLAB_KEY` are both needed. The igloo's network mode must not be `none` |
| A guest's VS Code stays empty | Has the owner VS Code open in this igloo? Was the igloo made from a template built before live collaboration? Does the server run, with the same key? The agent's log says `agent.collab_unreachable` when it does not answer |
| JupyterLab tells a guest that only people who may run code can work on files | The igloo has another version of `jupyter-server-ydoc` than 3.0, which Iglu cannot guard. Build a new version of its template |
| A guest reads that the server is **not set up to give guests an editor** | Landlock is off on the node ([step 4](#4-switch-landlock-on-on-every-proxmox-node)). In the igloo, `journalctl -u 'iglu-guest-*'` says so too |

## Mock mode

`make demo` has a simulated collaboration server with one shared file in each igloo. Sign in as **Ines Ito**, make an igloo
and invite **Karl Kaya** and **Lola Lee** in other browsers. Carol Clark sees them in the live console.
