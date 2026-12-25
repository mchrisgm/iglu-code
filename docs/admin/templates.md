# Template versions

An igloo is cloned from a template, and a template is rebuilt from time to time, so
each build is a **version** (`base 2026.12.1`). Every igloo remembers the version it
was built from. Registering a build is covered in
[Proxmox](proxmox.md#templates-and-enrolment). Templates that people make of their own igloos
are [team templates](team-templates.md).

## Building a template

`scripts/build-template.sh` builds a template container on a Proxmox node. (For virtual
machines, see [below](#virtual-machine-templates).) The flavours
are `base` (Debian 12, git, build tools, code-server, the agent, gitleaks, mise, the
ODBC drivers for SQL Server, PostgreSQL and MariaDB, `sqlcmd` and `psql`, OpenSSH's
server, turned off until an igloo [allows a local editor](local-editor.md), a `dev` user
without sudo, and Debian security updates through the egress proxy), `python-data`
(adds Python 3.12 from uv, JupyterLab, pandas, papermill and the VS Code Python and
Jupyter extensions), `data-plus` (adds the Oracle Instant Client with SQL*Plus, the
MariaDB and SQLite clients, and the Python `oracledb`, SQLAlchemy, psycopg and pyodbc
packages) and `gpu` (`python-data` with NVIDIA's libraries and PyTorch, for one version of
the [nodes' driver](gpu.md#3-build-a-template)).

Every template brings the shared editor for [live collaboration](collaboration.md), with Iglu's changes in `deploy/template/collab`.
Igloos of older versions do not have it.

Every template ships Iglu's editor integrations (spec §12.20). Build them once per
release with `make clients`, which needs Node.js, Python 3 with `build` and R, and puts
`iglu.vsix`, the `jupyterlab_iglu` wheel and `igluaddin.tar.gz` in `bin/clients`. Copy
that folder with the repository to the node, or point `CLIENTS` at it.

On the node, as root, from a copy of the repository:

```sh
pveam update && pveam available --section system   # once: find the Debian 12 standard template
pveam download local <debian-12-standard file>
IGLU_URL=https://<network.iglu_internal_ip>:8788 AGENT=bin/iglu-agent CA=iglu-internal-ca.pem \
  scripts/build-template.sh python-data
```

`CA` comes from `iglu-admin internal-ca` on the Iglu host. Optional variables: `VMID`
(default: the next free id), `POOL` (`iglu`, the pool Iglu's token sees), `STORAGE` (`local-lvm`), `BRIDGE` (`vmbr0`; the build
downloads packages through it, with DHCP), `OSTEMPLATE`, `TEMPLATE_ID` (default: the
flavour), `GPU_DRIVER` (for `gpu`; default this node's), `OUT` (`/root/iglu-templates`), `CLIENTS` (`bin/clients`) and `DATA_HELPER` (the `iglu-data` binary, default beside `AGENT`; `make build` puts both in `bin/`). The version defaults to the year, month and
build number, such as `2026.12.1`; give a second argument to choose it.

The script creates an unprivileged container, runs `deploy/template/provision.sh` in
it, writes the package manifest (and an SBOM if `syft` is installed on the node), empties
the machine ID, removes its network card, turns the container into a template and adds it to
`/etc/iglu/templates.list` for the nightly rescan. It prints the vmid, the build ID, the
enrolment key and the `iglu-admin template register` command to run on the Iglu host
with the manifest folder. The key is printed once and not kept on the node.

A template whose igloos need particular hardware names the node labels they need with
`--node-labels`, such as `--node-labels gpu`. Placement then puts them only on nodes an
admin has given those labels in Admin → [Cluster](cluster.md#placement).

Downloads are pinned to a version and SHA-256 at the top of `provision.sh`: code-server,
gitleaks, mise, uv, ttyd, RStudio Server, the Oracle Instant Client and the key of NVIDIA's repository. Debian,
Microsoft and NVIDIA packages are checked by apt against their repositories' signing keys. To move to a newer version,
change the version and its hash together.

A program that you add to the template, or that somebody with `sudo` installs, may come with a systemd unit that shuts itself in,
with `PrivateTmp`, `ProtectSystem` or the like. In a container igloo without docker it fails with `status=226/NAMESPACE`, because Proxmox lets nothing be
mounted there. Turn those options off for that unit in `/etc/systemd/system/<unit>.d/iglu.conf`.

The image also holds what other features need: the git credential helper, the `iglu-data`
helpers for [data sources](data-sources.md) and the tools the firm's
[code-quality hooks](code-quality.md) run. Default language versions are baked in only when
you ask, as below.

### Baking in the default languages

So new igloos start fast, bake the default language versions into the template. On the
Iglu host, write them to a folder, then copy the folder to the node:

```sh
iglu-admin runtimes export /var/lib/iglu/template-runtimes
```

It takes every `runtimes.defaults` a policy attached to a group sets, and writes the
newest published version each one matches, with its SHA-256. Build with
`RUNTIMES=<folder>` and each version is unpacked into `/opt/iglu/runtimes`; igloos find
it there and do not download it again. Without `RUNTIMES` the template has none, and
igloos download their languages at first start.

For a [Windows template](windows-igloos.md#3-build-a-template) add `--windows` to the export, which then writes the builds for Windows, and give the folder to
`iglu-admin template build` with `--runtimes`.

### Monthly rebuild

Rebuild every flavour once a month, so templates carry the current defaults and Debian
updates. Set `POOL` too if Iglu's pool is not `iglu`. One line per flavour in `/etc/cron.d/iglu-template-rebuild` on the node, with an
SSH key that may run the export on the Iglu host:

```sh
0 3 1 * * root umask 077; R=/var/lib/iglu/template-runtimes; ssh <iglu host> "iglu-admin runtimes export $R" && rsync -a --delete <iglu host>:$R/ $R/ && cd /opt/iglu && RUNTIMES=$R IGLU_URL=https://<internal ip>:8788 AGENT=/opt/iglu/bin/iglu-agent CA=/etc/iglu/iglu-internal-ca.pem scripts/build-template.sh python-data >>/root/iglu-template-rebuild.log 2>&1
```

Then, for each flavour:

1. **Register** the build. The log holds its enrolment key and its `iglu-admin template
   register` command. New igloos use it from then on, because they take the newest version that
   is not blocked.
2. **Scan** it and import the result ([Vulnerability scans](#vulnerability-scans)).
3. **Try it:** make an igloo, open each app, install a package, attach a data source. If
   something is wrong, block the version, and new igloos go back to the one before.
4. **Deprecate** the old version a few days later, in Admin → Templates. Owners of igloos on it
   see that on the igloo's card, with a way to [move](#move-to-new-template).
5. **Block** the old version once nobody needs it, or at once if it has a hole that matters:
   igloos still on it are saved and stopped after the grace period.

## Virtual machine templates

A template for [virtual machine igloos](vm-igloos.md) is built by
[Packer](https://developer.hashicorp.com/packer), started on the Iglu host with
`iglu-admin template build`. The flavour `linux-vm` is Debian 12 with everything
`python-data` has, and `gpu-vm` adds NVIDIA's driver and PyTorch for a machine with a
[whole graphics card](gpu.md). Packer makes a virtual machine on a node, lets Debian's installer
answer its own questions, runs the same `provision.sh` as the containers, scans the result
with Trivy, cleans it and turns it into a template. The command then registers the template
and stores its scan, so nothing has to be copied between machines.

### Once, before the first build

1. **Install Packer** 1.11 or newer on the Iglu host
   ([download](https://developer.hashicorp.com/packer/install)). The build pins the version of
   the Proxmox plugin, and `packer init` fetches it from github.com. On a host that cannot reach
   GitHub, install the plugin's release from a file with `packer plugins install --path`.
2. **Make a token for builds.** Packer needs more rights than Iglu has, such as typing on a
   machine's console and uploading an installer. So it gets a token of its own, which the Iglu
   server never uses. On any node, as root:

   ```sh
   TEMPLATE_BUILDER=1 ISO_STORAGE=local BUILD_BRIDGE=vmbr0 scripts/create-proxmox-role.sh iglu local-zfs   # pool, igloo storage
   ```

   Keep the secret it prints in the secrets store and name it in `templates.build_token_ref`, or set it as
   `IGLU_PVE_BUILD_TOKEN_SECRET` when you run a build.
3. **Set where builds run**, in Admin → Settings:

   | Setting | What it is |
   |---|---|
   | `templates.build_node` | The node that builds. |
   | `templates.build_bridge` | The bridge of the build machine, `vmbr0` by default. It needs DHCP and a way to the internet. |
   | `templates.iso_storage` | The storage that keeps Debian's installer, `local` by default. |
   | `templates.iso_mirror` | Where the installer comes from. Its checksum is pinned, whichever mirror you choose. |
   | `templates.build_token_id` | `iglu-build@pve!packer`, if you used the script. |
   | `templates.build_token_ref` | The secret in the secrets store with the token's secret. |

4. **Open ports 8000 to 9000** on the Iglu host for the build bridge. The installer fetches its
   answers from Packer there. They hold no secret, and the installer checks their digest.

Use a bridge that igloos and visitors are not on. While a build runs, its machine accepts
SSH with a key made for that build alone. Root has no password.

### Building

On the Iglu host, from a copy of the repository, with the server's environment:

```sh
make build clients
iglu-admin template build --flavour linux-vm
```

Most of the time goes to downloads and the installer. The version defaults to the next number of the month, such as
`2026.12.1`. `--runtimes <folder>` bakes language versions in, as [above](#baking-in-the-default-languages).
`iglu-admin template build --help` lists the rest. The folder `~/iglu-templates/<id>-<version>`
(or `--out`) keeps the log, the package manifest, the SBOM and the scan.

The flavour `windows` is built the same way, from Microsoft's installer image and with a few more things to
prepare ([Windows igloos](windows-igloos.md#3-build-a-template)).

New igloos use the template at once, but only people whose policy allows virtual machines
see it. If a build fails, Packer deletes the half-made machine, and the log says at which step
it stopped. If it was cut off (the host went down, say), delete the machine named
`iglu-<id>` on the build node yourself.

Rebuild it each month like the others, on the Iglu host:

```sh
# /etc/cron.d/iglu-vm-template-rebuild
PATH=/usr/local/bin:/usr/bin:/bin
0 4 1 * * root set -a; . /etc/iglu/iglu.env; cd /opt/iglu && iglu-admin template build --flavour linux-vm >>/var/log/iglu-vm-template.log 2>&1
```

## Seeing the versions

**Admin → Templates** shows each template with its versions, newest first: the status,
when it was built, its container, the agent inside it, how many igloos use it, and the
newest scan's findings by severity (critical and high in red), with the worst ones
behind **Worst findings**. People with `catalog.templates.manage` also get **Make
current**, **Deprecate** and **Block** on each version; each asks for confirmation and
says what happens to new and existing igloos.

`GET /api/admin/templates` lists every version of every template, newest build first,
with its status, its container on Proxmox, when it was built, the agent inside it and
how many igloos were built from it. It needs `policies.read`, because policy editors
choose templates in `igloos.allowed_templates`.

## Which version new igloos get

New igloos are made from the newest version of a template that is not blocked. Blocking
the newest version sends new igloos back to the one before it; the template is closed
only when every version is blocked. The new-igloo dialog shows that version, its
status, the findings of its newest scan, and a "Recommended for analysts" tag on the
`python-data` and `data-plus` flavours.

## What owners see

An igloo's card on the Dashboard shows **Update available: VERSION** when its template
has a current version built after the one the igloo came from. When its version is
blocked, the card warns that it will be saved and stopped at the end of
`igloos.blocked_template_grace_days`, and once that date has passed, that it stays
stopped. `GET /api/igloos` carries both as `template_update` and
`template_blocked_until`. A card whose version is deprecated shows **Template version
deprecated** (`template_deprecated`).

## Patch now

A running igloo's card has **Patch now**. The igloo shows "Installing security updates"
while its agent runs the Debian security upgrade through the egress proxy or the
firm's apt mirror, then is running again, and the owner gets a notice naming the
packages that changed (or why the upgrade failed). It patches that igloo only; the
template's next build carries the updates for new igloos.

## Move to new template

A running, stopped or saved igloo whose template has a newer current version shows
**Move to new version**. Its owner names the new igloo (the old name with `-2` is suggested), and
Iglu makes it from the newer version with the same description, settings and
repository list, checked against what the owner may have now. When the new igloo is
first configured, Iglu copies `/home/dev/work` from the old igloo into it, as a tar
stream through both agents and Iglu (neither igloo reaches the other), instead of
cloning the repositories again. The new igloo's card shows the progress. Tools
installed by hand and files outside the work folder are not copied.

The work folder may hold at most `igloos.migrate_max_gb` (default 20, seeded from
`MIGRATE_MAX_GB`); a larger one is refused before anything is made. Once the copy is
done the owner gets a notice and the new card offers to delete the old igloo, with the
usual typed-name confirmation; Iglu never deletes it on its own. If the copy fails,
the new igloo is running and empty, the old one is untouched, and the owner is told
why.

Only the owner can move an igloo. A stopped or saved one moves too, including one
whose template version is blocked past its grace period and so cannot start: Iglu
starts its container only for the copy (it shows "Starting"), with nothing opened to
anyone, and stops it again after. A stopped igloo's folder is measured when the copy
starts, so one over the cap gives a new, empty igloo and a notice saying why.

## Current, deprecated and blocked

| Status | New igloos | Igloos already on it |
|---|---|---|
| `current` | allowed | nothing changes |
| `deprecated` | allowed, with a warning | nothing changes |
| `blocked` | refused | the owner is warned, and after `igloos.blocked_template_grace_days` (default 14) the igloo is saved and stopped and cannot start; it can still move to a newer version |

Set it with `PUT /api/admin/templates/{template}/versions/{version}/status` and a body
such as `{"status": "deprecated"}`. It needs `catalog.templates.manage` and a sign-in
from the last few minutes, and is audited as `template.status` with the status before
and after.

The grace period counts from the first time a version was blocked. Marking it
`current` or `deprecated` again ends it, and blocking it later starts a new one.

New igloos take the newest build of a template. If that build is blocked they are
refused, so block an old version, not the newest one, unless you mean to stop new
igloos from that template. Blocking a version also deprecates every
[team template](team-templates.md#looking-after-them) that came from it.

## Vulnerability scans

Scan a template's files on the Proxmox host with Trivy or Grype and give the JSON
report to Iglu on the Iglu host:

```sh
trivy rootfs --quiet --scanners vuln --format json /path/to/rootfs > scan.json   # on the Proxmox host
# or: grype dir:/path/to/rootfs -o json > scan.json
iglu-admin template import-scan --id base --version 2026.12.1 < scan.json   # on the Iglu host
```

`import-scan` needs `IGLU_DATABASE_URL` and `IGLU_ENC_KEYS`, as `iglu-server` does. It
keeps a summary, not the report: how many findings there are of each severity, how
many of those have a fix available, and the worst twenty with their package, installed
version and fixed version. `GET /api/admin/templates` returns it as `vulnerabilities`
with `scanned_at`. A later scan of the same version replaces the summary. Each import
is audited as `template.scan`.

On the node, `scripts/scan-template.sh VMID` mounts the template's disk (its largest partition), runs Trivy
(or Grype if Trivy is not installed; `SCANNER=grype` chooses), unmounts it and prints the
report, so the two steps above become:

```sh
scripts/scan-template.sh 9000 | ssh iglu-scans@<iglu host> --id base --version 2026.12.1
```

### Nightly rescan

New vulnerabilities are published every day, so rescan the templates each night. On the
Iglu host, give the node's root SSH key a forced command that can only import a scan.
In `~iglu-scans/.ssh/authorized_keys`:

```text
command="/opt/iglu/scripts/import-scan-ssh.sh pve1",restrict ssh-ed25519 AAAA... root@pve1
```

`import-scan-ssh.sh` accepts only `--id ID --version VERSION`, or `storage-check` for a
[storage encryption check](storage-encryption.md#the-check) of the node named after it, reads
`IGLU_DATABASE_URL` and `IGLU_ENC_KEYS` from `/etc/iglu/admin.env` (readable by
`iglu-scans` alone) and runs `iglu-admin template import-scan`, or `iglu-admin storage import-check`. Then on each node:

```sh
# /etc/cron.d/iglu-template-scans
30 2 * * * root /opt/iglu/scripts/scan-template.sh --all ssh -i /root/.ssh/iglu-scans iglu-scans@<iglu host>
```

`--all` scans every template in `/etc/iglu/templates.list`, skipping any that no longer
exist, and every virtual machine template on the node that `iglu-admin template build` made. It
exits non-zero if one failed. A virtual machine's disk is opened read-only through `qemu-nbd`,
which Proxmox ships.

When a scan of a `current` version finds something with a fix available at the
severity in **Severity that deprecates a template version**
(`templates.vuln_block_severity`, default `critical`, seeded from
`VULN_BLOCK_SEVERITY`) or worse, Iglu marks the version `deprecated` and tells everyone
who may manage templates. A finding with no fix yet does not count, because a rebuild
would not remove it. Choose `none` to switch this off. Iglu never blocks a version by
itself, and never makes a deprecated version current again: both are an admin's
decision.
