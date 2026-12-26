# Windows igloos

A Windows igloo is a [virtual machine](vm-igloos.md) with Windows 11 or Windows Server and a desktop
that people use in their browser (spec §12.18). It is for work that needs Windows itself, such as
Excel with its add-ins, or a vendor's program. For everything else a Linux igloo starts sooner, costs less
and [does more](#what-a-windows-igloo-does-not-have).

![A Windows desktop in the browser](../screenshots/windows-desktop-desktop.png)

The browser talks to Iglu alone. Iglu passes the desktop to `guacd`, the gateway of
[Apache Guacamole](https://guacamole.apache.org/), which speaks Windows' remote desktop protocol to
the igloo. Nobody has a password for it: Iglu makes a new one at every start and signs people in.

## Turn it on

### 1. Settle the licences

Read [Licensing decisions for IT](../../README.md#licensing-decisions-for-it) first. Then set, in Admin → Settings:

| Setting | What it is |
|---|---|
| **Windows licensing** (`windows.licensing_model`) | Which kind of licence you chose. It is a note for your own records |
| **Windows licences** (`windows.licences`) | How many Windows igloos they cover. Admins see a warning when there are more |
| **Windows activation server** (`windows.activation_server`) | The address of your Key Management Service, if you activate Windows with one. Windows igloos may then reach TCP port 1688 there. Windows asks it by itself, a while after it starts |

An igloo belongs to no domain, neither Active Directory nor Entra, so activation through either does not work.

### 2. Run guacd

`guacd` runs next to Iglu, as the same user, and shares one folder with it. The folder holds
recordings, and files on their way between a browser and an igloo. Put it on
[an encrypted volume](storage-encryption.md).

**With Docker Compose:**

```sh
install -d -o 65532 -g 65532 -m 0700 /var/lib/iglu/desktop
docker compose -f deploy/docker-compose.yml --env-file /etc/iglu/compose.env --profile windows up -d guacd
```

**With systemd**, run the same image as the user `iglu`. (`deploy/docker-compose.yml` has the image with its
digest.)

```sh
install -d -o iglu -g iglu -m 0700 /var/lib/iglu/desktop
docker run -d --name iglu-guacd --restart unless-stopped --network host \
  --user "$(id -u iglu):$(id -g iglu)" --env HOME=/tmp --read-only --tmpfs /tmp \
  --cap-drop ALL --security-opt no-new-privileges \
  --volume /var/lib/iglu/desktop:/var/lib/iglu/desktop \
  guacamole/guacd:1.6.0@sha256:<digest> -b 127.0.0.1
```

Then set **Folder shared with guacd** (`desktop.shared_path`) to `/var/lib/iglu/desktop` in Admin →
Settings, or `IGLU_DESKTOP_PATH` before Iglu's first start. **Remote desktop gateway**
(`desktop.guacd_address`) is `127.0.0.1:4822` unless you change it.

Whoever reaches `guacd` can use it to open connections, and Iglu tells it each desktop's password without
encryption. So let it listen on `127.0.0.1` only, as above. With [several Iglu
servers](high-availability.md), run one on each, and put the folder on storage they share.

### 3. Build a template

You need everything a [virtual machine template](templates.md#virtual-machine-templates) needs, and also:

- **Microsoft's installer image**, in the language you want, from your licence portal, on a Proxmox storage. The build
  accepts Microsoft's licence terms in the firm's name. Microsoft's evaluation copies do for a trial, but their igloos cannot
  become [team templates](team-templates.md#when-something-fails).
- `xorriso` or `mkisofs` on the Iglu host, which put the build's files on a CD.
- **Port 5986** of the build machine open to the Iglu host. Packer talks to Windows there, over TLS with a certificate that
  Windows made itself and nobody checks. So use a build bridge that only you can reach.

On the Iglu host, from a copy of the repository, with the server's environment:

```sh
make build clients
iglu-admin template build --flavour windows --windows-iso local:iso/windows-11-enterprise.iso \
  --id windows-11 --name "Windows 11" --node-labels windows --with python,r --programs ./our-programs
```

| Option | What it does |
|---|---|
| `--windows` | `11` (the default), `2025` or `2022` |
| `--windows-language` | The image's language, `en-US` unless you say so. An image holds one language, and another one here stops Windows' installer |
| `--windows-image` | The edition's name inside the image, if it is not the usual one. Some languages translate it, as in `Windows 11 Entreprise`. In Windows, open the image and list its names with `dism /Get-WimInfo /WimFile:D:\sources\install.wim` |
| `--with` | Adds `python`, `r`, `oracle` (Oracle's Instant Client and its ODBC driver) and `nvidia` (the driver for a [graphics card](gpu.md), about 2 GB; you accept NVIDIA's licence with it), comma-separated |
| `--runtimes` | A folder of [language versions](templates.md#baking-in-the-default-languages) that igloos then have from the start and need not download |
| `--programs` | A folder of your own. Its `install.ps1` runs as the last step before Windows' updates, which is where Office and vendors' programs go |
| `--node-labels` | Keeps the igloos on nodes with that [label](cluster.md#placement). Windows Server is licensed by the cores of the nodes it runs on, so this can matter for your licences |

The template gets Microsoft's updates, Git for Windows, VS Code, Edge, the ODBC drivers for SQL Server,
PostgreSQL, MariaDB and SQLite, mise, the tools of the [checks at commit](#checks-at-commit), and Iglu's agent and `iglu-data`. VS Code comes with [Iglu's extension](editor-integrations.md), Ruff and Prettier, and with
`--with python` also with those for Python and Jupyter. It installs them when somebody first opens it, and the firm's list of allowed extensions
always includes them. Windows' own automatic updates are off in igloos, because
[Iglu installs the security updates](operations.md) in its maintenance window. Every download is pinned to a
version and its SHA-256 in `deploy/packer/windows/setup.ps1`.

The [nightly scan](templates.md#vulnerability-scans) covers the programs in a Windows template. Trivy has no list of holes in Windows itself, so
rebuild the template each month, after Microsoft's updates come out.

> **Tried in virtual machines like Proxmox's, not on a real Proxmox node.** Microsoft's evaluation images of Windows Server 2022,
> Windows Server 2025 and Windows 11 were installed, updated and made into templates with the steps of this build. Igloos started from
> them, with their desktops, a duplicate and a team template (D-1022). What Proxmox itself does in a build,
> **Finish** and **Resume**, installers in other languages, a graphics card and activation with a volume licence have not been tried
> ([#415](https://github.com/mchrisgm/iglu-code/issues/415)). Try your first template by hand before you give it to people.
>
> Windows Server 2022 froze in some of these machines on AMD processors of the Zen 4 and Zen 5 kind, where Windows Server 2025 ran. If yours does, use Windows Server 2025.

### 4. Allow it in a policy

| Setting | What to set |
|---|---|
| **Igloo kinds** (`workspace.kinds`) | Add **Windows virtual machine** |
| **Windows templates** (`workspace.windows_templates`) | The template's id, such as `windows-11`. The list **Templates** is for Linux only |
| **Virtual machine sizes** (`workspace.vm_sizes`) | Windows 11 needs [2 cores, 4 GB of memory and 64 GB of disk](https://learn.microsoft.com/windows/whats-new/windows-11-requirements) at the least. With 8 GB it is pleasant to use |
| **File download**, **File upload** (`features.file_download`, `features.file_upload`) | See [below](#clipboard-and-files) |
| **Administrator rights in the igloo** (`features.sudo`) | See [below](#administrator-rights) |
| **Terminal** (`features.terminal`) | [PowerShell in a browser tab](#powershell-in-the-browser), beside the desktop |
| **Desktop session recording** (`audit.session_recording`) | See [below](#recording) |

People then choose **Windows virtual machine** under **Kind** in the New igloo dialog, and Learn offers them a tutorial.

## What people get

The igloo's **Desktop** opens in a browser tab, as large as the window. Closing the tab leaves the programs
running until the igloo stops. **Finish** saves its disk, and **Resume** starts Windows again. Work
belongs in `C:\Users\iglu`, and the igloo's repository is in its folder `work`. The shortcut
**Start here** on the desktop explains the rest to them.

Sound comes out of the browser. Microphones and printers are not passed on.

### PowerShell in the browser

With **Terminal** in the policy and in the igloo's settings, the igloo's **Open** menu offers a terminal too. It runs Windows'
own PowerShell as the igloo's user, in the folder `work`, with the same variables, secrets, network drives and git sign-in as the
desktop, and works while nobody has the desktop open. A program with a window does not show there: start it on the desktop.

Several tabs are several shells. Closing one ends its shell, and what still runs in it. The terminal is the owner's alone. Guests and
support staff see the desktop.

It comes with the template, so igloos of an older template have it after an [update](templates.md).

### Jobs, sites and tunnels

[Jobs](jobs.md), [hosted sites](hosting.md) and the tunnels of the [iglu command](command-line.md) follow the same policies as in
Linux igloos. They run as the igloo's user, with the variables, secrets and network drives of the terminal, whether or not anybody
has the desktop open. Three things differ:

- A program is ended at once when a job is cancelled, runs out of time or its site is paused. Windows has no signal that asks it to finish first.
- What runs ends when the person gets or loses administrator rights. A site's program starts again by itself, a job does not.
- The remote desktop itself (port 3389) can be neither hosted nor tunnelled, because that would get round its recording.

The work folder is `C:\Users\iglu\work`. A script runs as `powershell` with the arguments `-File` and its name. A notebook job needs a template made `--with python`.
All of this comes with the template, so rebuild it for igloos you made before.

### AI assistants

[A person's own AI assistant](mcp.md) works with files there and runs commands in PowerShell, by the same rules as in Linux igloos.
The igloo's agent brings this, so no template needs a rebuild.

### Their own editor, settings and dotfiles

A [local editor](local-editor.md) over SSH, [settings sync](settings-sync.md) and [dotfiles](settings-sync.md#dotfiles) follow the same policies as in
Linux igloos. What is different in Windows is on those two pages. They come with the template too.

### Languages and a repository's own setup

People pick [language versions](runtimes.md#in-windows-igloos) from the catalogue as in Linux igloos, and the igloo follows the versions that a repository pins. The catalogue needs
the builds for Windows first. Python and R from `--with python,r` are for igloos in which nobody picks a version.

The [setup steps](repo-setup.md#in-windows-igloos) of a `.iglu.yml` run too. Both come with the template, so rebuild it before you publish the first build for Windows.

### Checks at commit

The firm's [code-quality checks](code-quality.md#in-windows-igloos) and [secret scanning](secret-scanning.md) run at each commit and push, whichever program starts Git,
with the same profile and rules as in Linux igloos. The tools for them are part of every Windows template.

A clone has the line ends of the repository, as in Linux (`core.autocrlf` is `input`), and not Windows' own. Prettier would otherwise report every file.
A repository that needs others for some files, such as `.bat`, says so in its `.gitattributes`.

### Working together

The owner can [invite colleagues](collaboration.md) to see the desktop while they have it open. With **Guest terminals** in the owner's policy,
those who pair can use its mouse and keyboard, because a keyboard on a desktop can start any program. A guest's clipboard and files
stay out of it.

### Clipboard and files

| Policy | Copy text out | Paste text in | Move files |
|---|---|---|---|
| Download **on** | Yes | | |
| Upload **on** | | Yes | |
| Both **on** | Yes | Yes | Yes |

Download set to **approval** counts as off here, because nobody could look at the screen's clipboard first.

Files pass through a drive named **Iglu**, which people see in the desktop and beside it in the browser. It is
theirs for that one connection, holds up to 4 GB and is emptied when the desktop closes. Every file that goes to the
browser is checked and audited [like any direct download](downloads.md). A photo or a copy of the screen is
always possible, as with everything people can see.

### Administrator rights

People are standard users of Windows, unless `features.sudo` is on. As an administrator someone can read
every credential in the igloo, including those of data sources that sign in with a [service
account](data-sources.md). So Iglu does not attach such a source to a Windows igloo with administrator rights, nor to
one that had them before, because a program that was installed then may still be there. Turning the setting off or
resetting the igloo does not change that: the person needs a new igloo. Sources that sign in as the person
themselves work either way.

Windows settles someone's rights when they sign in. A change of the setting counts on the desktop at the next sign-in. The terminal
ends and starts again with the new rights at once.

### Data

People attach sources as in a Linux igloo:

- **Databases** are ODBC data sources of Windows, with names that start with `IGLU_`. Excel lists them under
  **Get Data → From Other Sources → From ODBC**. Python and R take the same names. Those of Oracle need a template made `--with oracle`.
  For SQLite files there is the driver `SQLite3 ODBC Driver`.
- **Network drives** (SMB) are connected by the igloo itself, as drives from `Z:` backwards. NFS is not
  offered. Windows signs the person's whole session in to the file server, so with a service account they can
  open everything there that the account can, and write where it can. Give such sources an account with no
  more rights than that. A source that allows only some folders of its share is not attached to a
  Windows igloo with a service account.
- **APIs and object storage** work through `iglu-data`, as [everywhere](data-sources.md).

### Secrets

What Iglu gives an igloo are variables of the desktop's and the terminal's sessions, which Windows keeps in memory, and files in
`C:\ProgramData\Iglu\run`. Windows encrypts those files with a key that needs the desktop's password. Iglu makes a new
password at each start and stores it nowhere in the igloo, so save points, backups and the disk itself hold nothing that can be read.
Somebody with [administrator rights](#administrator-rights) in the igloo can still get at them while it runs.

## Recording

A Windows igloo is recorded in two ways at once: the screen of its desktop, and the commands typed in PowerShell, on the desktop and in the
browser ([Command audit](command-audit.md)). Both are on when a policy sets **Desktop session recording** or **Command
audit**, or when the person turns recording on for their igloo: with one of the two alone, the other way in would leave no trace. A data source that asks for
command audit attaches only to a Windows igloo that is recorded.

Commands are recorded in Windows PowerShell and in PowerShell 7, if you install it. What people type into `cmd.exe`, the PowerShell ISE or
another program is only on the recording of the screen. Over [SSH](local-editor.md) there is no screen to record: what somebody types at PowerShell's prompt there
is kept, and a command given to `ssh` itself is not, as in Linux igloos. Commands typed on the desktop are marked `desktop`. While
[guests](collaboration.md) use its keyboard, the recording of the screen shows who was there.

**A recording shows everything that was on the screen**, which includes private messages someone
opened. Go through [the same questions first](command-audit.md#before-you-turn-it-on), with HR and legal. People see that they are recorded, in the
New igloo dialog and all the time above the desktop. Key presses are not kept.

If a desktop that must be recorded cannot be, because the folder is full or `guacd` cannot write to it, it does not
open, and one that is open closes.

[Command auditors](command-audit.md#reading-commands) alone can play recordings, in Admin → Command
audit. They stay for `privacy.retention_recordings_days`, 180 days unless you change it. How large they are
depends on how much moves on the screen, so watch the folder's volume in the first weeks.

## What a Windows igloo does not have

- VS Code in the browser, JupyterLab and RStudio (programs in Windows take their place);
- Docker;
- a part of a [graphics card](gpu.md): it can have a whole one, which needs a template built with `--with nvidia`.

Their settings are hidden for Windows igloos and have no effect on them. The firm's list of allowed VS Code extensions
does apply, and so do [secrets](secrets.md), as variables and as files, and [package settings](packages.md#in-windows-igloos) with their
sign-ins and locks. The [live console](live-console.md) reads the agent's log. What holds for [virtual machine igloos](vm-igloos.md#what-else-is-different) holds here too.

## When something is wrong

| What people see | Look at |
|---|---|
| **Iglu could not open the desktop** | Is `guacd` running, at the address in Settings? Iglu's log says why, as `desktop.failed` |
| **This desktop is getting ready** for minutes | The igloo's agent has not reported that Windows is ready. The first start takes several minutes, and up to 15 in Windows 11, which sets itself up first |
| **This desktop must be recorded, and the recording stopped** | Is the shared folder set, with free space, and does `guacd` run as Iglu's user? |
| There is no **Iglu** drive | Upload and download are not both on, or the shared folder is not set |
| **Activate Windows** in the corner | The activation server. It answers Windows 11 only once 25 computers have asked it, and Windows Server once 5 have |
| The igloo never starts | On Proxmox, open the machine's console. If Windows shows its setup, the template was not sealed. Look at the build's log |
