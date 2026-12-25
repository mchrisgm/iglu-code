# Proxmox

Iglu creates and runs igloos on a Proxmox VE cluster, as LXC containers or as [virtual
machines](vm-igloos.md), through the Proxmox API with an API token (spec §12.1). This page covers connecting Iglu to the
cluster. Until `cluster.pve_url` is set Iglu runs, but no igloo can be created.

## Before you start

- **Storage.** Igloo disks need a storage that holds snapshots and clones, because save
  points are snapshots: ZFS (`zfspool`), LVM-thin (`lvmthin`) or Ceph RBD (`rbd`).
  Directory storage and plain NFS cannot. Iglu checks the storage's type when it starts
  and refuses to start with any other kind. Only on ZFS do save points count against
  disk quotas ([Capacity](capacity.md)).
- **A resource pool** for igloos, `iglu` unless you choose another name. Put the igloo
  templates in it too, so the token can clone them.
- **The cluster's firewall**, which Proxmox leaves off. Without it igloos can reach each other, so
  Iglu does not let them run: [turn it on](network.md#turn-on-the-clusters-firewall-first).
- **A range of ids** for containers and virtual machines, kept clear of other guests, `20000-29999` by default.

## Create the API token

On any node, as root:

```sh
scripts/create-proxmox-role.sh iglu local-zfs vmbr1   # pool, storage, igloo bridge
```

It creates the user `iglu@pve`, the role `IgluProvisioner` and the token
`iglu@pve!iglu`, and prints the token's secret once. The role holds only:

`VM.Allocate VM.Clone VM.Audit VM.Config.CPU VM.Config.Memory VM.Config.Disk
VM.Config.Network VM.Config.Options VM.PowerMgmt VM.Snapshot VM.Snapshot.Rollback
VM.Backup VM.Migrate VM.Config.Cloudinit VM.GuestAgent.Audit Datastore.AllocateSpace
Datastore.Audit SDN.Use`

and it is granted on three paths: the pool (`/pool/iglu`), the igloo storage
(`/storage/<storage>`) and the igloo bridge (`/sdn/zones/localnetwork/<bridge>`). If
igloos use an SDN VNet instead of a plain bridge, grant the role on
`/sdn/zones/<zone>/<vnet>` instead. Iglu follows only the tasks it started itself.

A second role, `IgluNodes`, gives `Sys.Audit` on `/nodes`. Proxmox shows how large and how busy a node is
only with it, and without that every igloo waits for a node whose size Iglu knows. It lets the
token read the nodes and change nothing. That covers their disks, tasks and firewall rules, and the configuration of every guest on
them, also outside the pool, without passwords and keys.

`VM.Migrate` moves igloos off a node that is drained. `VM.Config.Cloudinit` and
`VM.GuestAgent.Audit` are for virtual machines: the first gives them their address, the second
reads the address they really have. If you made the token before the script granted these, run it
again with the same arguments. The token's secret stays as it is.

For [igloo backups](backups.md), pass the backup storage as a fourth argument
(`scripts/create-proxmox-role.sh iglu local-zfs vmbr1 pbs`). A role `IgluBackupJobs` then gives `Sys.Audit` and
`Sys.Modify` on `/` without propagation, which Proxmox checks to list and change the cluster's backup jobs. A role
`IgluArchive` on that storage gives `Datastore.Allocate`, `Datastore.AllocateSpace` and `Datastore.Audit`. Proxmox asks
for the first to make a job for the storage. It covers every backup there, other guests' too, so use a storage, or a namespace
of a Proxmox Backup Server, for Iglu alone. It does not let the token change the storage's configuration. The
script also makes the pool `iglu-drill` and grants the role on it: [restore
drills](backups.md#restore-drills) restore into it, apart from the igloos. For another name, put
`DRILL_POOL=<name>` in front and set `dr.drill_pool` to the same. If you made the token before this
pool existed, run the script again with the same arguments.

For [the archive](archive.md), pass its storage as a fifth argument. It gets `IgluArchive` too, because Proxmox
also asks for `Datastore.Allocate` to list, restore or delete a backup whose container is gone. Keep that storage for archives.

For [full exports](exports.md#set-up-the-storage) of igloos, pass their storage as a sixth argument. It gets the
same role, for the same reason, and must be a storage that holds nothing else.

For [data sources](data-sources.md) that igloos reach directly, such as databases and
network drives, run it with `IGLU_DATA=1` in front. A role `IgluDataSources` gives
`Sys.Audit` and `Sys.Modify` on `/` without propagation: Proxmox checks those to read and
change the cluster's IPSets, where Iglu keeps the addresses igloos may reach
(`iglu_services`). They also cover the rest of the cluster firewall and the backup jobs, so
leave them out when no data source is attached directly.

For virtual machines with a [whole graphics card](gpu.md), run it with `IGLU_GPU=1` in front. A role `IgluGPU`
gives `Mapping.Use` on `/mapping/pci`, which Proxmox checks when Iglu copies or restores such a machine. The token cannot
give a machine a device with it: that takes `VM.Config.HWType`, which it does not have.

Proxmox lets only `root@pam` set bind mounts, which a token cannot do, so drive mounts
(§8.5) are set by `iglu-hostd` on the node, not through this token.

[Virtual machine templates](templates.md#virtual-machine-templates) are built with a token of
their own. `TEMPLATE_BUILDER=1` in front makes only that one.

## Settings

Set these in **Admin → Settings → Cluster, backup & DR → Proxmox**, or seed them from
the environment at the first start. Each needs a server restart.

| Setting | Environment seed | What it is |
|---|---|---|
| `cluster.pve_url` | `PVE_URL` | The API address, such as `https://pve1.firm.example:8006`. |
| `cluster.pve_token_id` | `PVE_TOKEN_ID` | The token, `iglu@pve!iglu`. Its secret goes in `IGLU_PVE_TOKEN_SECRET`, never in the database. |
| `cluster.pve_verify_tls` | `PVE_VERIFY_TLS` | Check the API's certificate (on by default). Turning it off needs two-person approval. |
| `cluster.pve_ca_file` | `PVE_CA_BUNDLE` | A PEM file on the Iglu server with the CA that signed the API's certificate. |
| `cluster.pve_storage` | `PVE_STORAGE` | The igloo storage. |
| `cluster.pve_pool` | `PVE_POOL` | The igloo pool, `iglu` by default. |
| `cluster.pve_vmid_range` | `PVE_VMID_RANGE` | Ids Iglu may use for containers and virtual machines, `20000-29999` by default. |

## When Proxmox is down

Iglu keeps running. `/readyz` lists `proxmox` as failing (it asks Proxmox at most every
30 seconds), and igloo actions fail with a message until Proxmox answers again. Every
call times out after 10 seconds; reads are tried three times, and a call that could
have started something on Proxmox is never sent twice.

## At startup

Each time Iglu starts it compares the cluster with its igloo records, once Proxmox
answers (it tries again every minute until then):

- A container or virtual machine tagged `iglu` that no igloo owns is an **orphan**. Iglu lists it
  under Admin → Cluster (needs `cluster.manage`) and in `iglu-admin orphans`, logs it,
  and never deletes it. Decide on Proxmox whether to keep or remove it.
- An igloo whose container is gone is put in error with "container missing".
- An igloo stuck in a transitional state (creating, starting, stopping and so on) for
  over 15 minutes is put in error. This one is also checked every minute while Iglu runs.
  The check waits until 21 minutes have passed with no progress, because one build step
  (installing languages) may take 20.

Each change is in the igloo's event log and the audit log (`igloo.recover`).

Container ids come from `cluster.pve_vmid_range`. One id is given at a time across all
Iglu instances, and the cluster is asked first, so an id another guest uses is skipped.

## Building igloos

New igloos wait in a queue and are built oldest first, four at a time per Iglu
instance. Each is cloned from its template container (a full clone into
`cluster.pve_pool`, on `cluster.pve_storage`, on the node the template is on), given its
size, address, MAC and tags, its disk grown, its firewall closed and started. It then
waits in "starting" until it checks in. Each step's duration is in the igloo's event
log; a step that fails puts the igloo in error with the reason.

Container templates must be unprivileged: Iglu refuses a privileged one. Igloos with
docker get the feature flags `nesting=1` and `keyctl=1`. Proxmox lets an API token set only
`nesting`, so [`iglu-hostd`](iglu-hostd.md) sets `keyctl` on the node. On a node without
it, docker may not start containers; the log then has `igloo.keyctl_missing`.

## Templates and enrolment

`scripts/build-template.sh` builds a template and does everything below for you; see
[Building a template](templates.md#building-a-template). Marking a version deprecated
or blocked is in [Template versions](templates.md).

Igloos reach Iglu on the internal listener: port 8788 on `network.iglu_internal_ip`,
HTTPS with a certificate from Iglu's own internal CA. Iglu makes the CA the first time
it starts and keeps its key encrypted with `IGLU_ENC_KEYS`. Templates must trust it:

```sh
iglu-admin internal-ca > iglu-internal-ca.pem   # goes into the template's trust store
```

Each template build has a random enrolment key. Register the build with the key on
stdin, so it stays out of your shell history:

```sh
iglu-admin template register --id base --version 2026.12.1 --vmid 9000 \
  --build-id <build id> --name "Base" < enrol-key.txt
```

Add `--manifest manifest.json` to import the build's package manifest (the Debian
and Python packages and the code-server and agent versions), and `--sbom sbom.cdx.json`
for its CycloneDX SBOM, such as `syft dir:ROOTFS -o cyclonedx-json` writes. With a
manifest and no SBOM, Iglu derives a CycloneDX SBOM from the manifest. Admin → System
status reads the code-server version from the manifest.

Iglu keeps only a hash of the key. When a new igloo first boots, its agent calls
`POST /internal/enrol` with its MAC, the key and the build ID. Iglu accepts it only from
the igloo's own address and MAC, while the igloo is starting, within 10 minutes of its
container starting, and once. The agent then gets its own token. Every refusal is in
the audit log (`igloo.enrol`, denied, with the reason).

### The agent

`iglu-agent` is a static binary (`make build` puts it in `bin/`). The template's
systemd unit starts it as root:

```sh
iglu-agent -iglu https://<network.iglu_internal_ip>:8788 -build-id <build id>
```

It reads the enrolment key from `/etc/iglu/enrol.key`, identifies the igloo by the MAC
address of `eth0` (`-iface`), and keeps its state in `/var/lib/iglu` (`-state`): its
self-signed certificate, made on first boot, its token, and only a hash of the token
Iglu presents to it. All three files are readable by root alone.

It then serves HTTPS on port 8081 and accepts a call only when it comes from
`network.iglu_internal_ip`, carries Iglu's token and is stamped within 60 seconds of
the igloo's clock. Iglu, for its part, trusts only the certificate the agent named at
enrolment. Today the agent answers `GET /status`, `POST /heartbeat`, `POST /sync`,
`POST /apply-config`, `POST /clone`, `POST /patch`, `GET /work-archive` and
`POST /work-archive`; it never runs a command Iglu names. It logs to the journal.

`POST /apply-config` writes code-server's configuration to
`/etc/iglu/code-server.yaml`, so the template's `code-server.service` must run as `dev`
with `CODE_SERVER_CONFIG=/etc/iglu/code-server.yaml`. code-server listens on port 8080
without its own sign-in (only Iglu's host can reach it), with telemetry and update
checks off, and with downloads and uploads disabled unless the igloo's
`features.file_download` or `features.file_upload` is `on`. The agent restarts
code-server only when that file changes. With `features.sudo` on it adds
`/etc/sudoers.d/iglu-dev` (`dev` may use sudo); with it off the file is removed.

It also writes the egress proxy variables to `/etc/iglu/proxy.env` and apt's proxy
to `/etc/apt/apt.conf.d/80iglu-proxy` (see [Igloo network](network.md#proxy-settings-inside-igloos)),
and restarts code-server when the variables change. So the template needs:

- `EnvironmentFile=-/etc/iglu/proxy.env` in `code-server.service`, so its terminals
  and extensions use the proxy;
- `/etc/profile.d/iglu-proxy.sh` with `set -a; [ -r /etc/iglu/proxy.env ] && . /etc/iglu/proxy.env; set +a`,
  for login shells;
- with Docker, the same `EnvironmentFile=` line in a drop-in for `docker.service`, so
  image pulls use the proxy.

It writes the package managers' files from the igloo's registry profiles (see
[Package registries](packages.md#the-files-a-profile-writes)) and removes those no
profile asks for any more. Their variables (`NPM_CONFIG_GLOBALCONFIG`, Go's,
`EXTENSIONS_GALLERY`) go into `/etc/iglu/packages.env`, and code-server restarts when
they change. So the template also needs:

- `EnvironmentFile=-/etc/iglu/packages.env` in `code-server.service`;
- `/etc/profile.d/iglu-packages.sh` with `set -a; [ -r /etc/iglu/packages.env ] && . /etc/iglu/packages.env; set +a`;
- `ca-certificates`, and `ca-certificates-java` where Java is installed, because the
  agent installs registries' CA bundles with `update-ca-certificates --fresh`.

For secrets (see [Secrets](secrets.md#how-secrets-reach-igloos)) the template needs:

- `/run` on tmpfs, as Ubuntu has it;
- `/etc/profile.d/iglu-secrets.sh` with `[ -O /run/iglu/secrets.env ] && . /run/iglu/secrets.env`,
  for login shells, and the same line at the end of `/etc/bash.bashrc`, so
  code-server's terminals (interactive shells that are not login shells) read it too.
  It is `-O` (the shell's own user owns the file) and not `-r`: `dev` can write the
  file, and a root shell opened in the igloo must not run it. Igloos from a template
  version built before 2026-12-24 have `-r`; until they are rebuilt, open root shells
  in them with `pct exec <id> -- /bin/sh`, which reads neither file.

When public registries are blocked and a profile gives apt a registry, the agent moves
Debian's own `/etc/apt/sources.list` and `/etc/apt/sources.list.d/debian.sources` to
`/etc/iglu/apt-defaults-off/`, and moves them back when that no longer holds.

`POST /clone` runs `git clone` as `dev` into `/home/dev/work/<repository name>`, so the
template needs a `dev` user and git 2.31 or later (the token travels in git's
`GIT_CONFIG_*` environment as an `Authorization` header for the repository's host
alone, never on the command line or on disk). Only https addresses are cloned (spec
§7: SSH to git hosts is blocked). A clone may take up to 10 minutes; use the shallow
option for very large repositories. `GET /status` reports each repository there with
its branch, changed files (counted, and the first 20 named) and unpushed commits.

`POST /patch` ("Patch now", spec §12.7) runs `apt-get update` and `unattended-upgrade`
as root, which installs the updates from the security origins the template's
`unattended-upgrades` is set up for, through the egress proxy or the firm's apt mirror
(the files `apply-config` wrote). It compares `dpkg-query` before and after and answers
with the packages that changed. It may take up to 10 minutes.

`GET /work-archive` and `POST /work-archive` carry `/home/dev/work` from one igloo to
another for "Move to new template" (spec §12.7). The first streams the folder as a tar
of folders, files and symbolic links (sockets, pipes and devices stay behind, owners are
dropped) and says in `X-Iglu-Work-Bytes` how many bytes of file content follow. The
second unpacks such a tar into the work folder as `dev`'s files. It refuses a name that
leaves the folder or passes through a symbolic link, anything that already exists, and
every other entry type (hard links, devices), and keeps only permission bits.

Every minute, and at once when groups, policies, overrides, grants or settings change,
Iglu reconciles each running igloo, eight at a time and from one Iglu instance at a
time. It lowers the igloo's settings to whatever the owner's entitlements now allow
(and tells the owner), pushes the agent configuration if it differs from what the agent
last applied, and puts back the baseline firewall if rules were added or removed by
hand. Each fix is an igloo event and an `igloo.reconcile` audit entry with what it
changed. Higher entitlements never raise an igloo's settings by themselves.

Once an igloo enrols, Iglu checks its agent answers, records the agent's version,
applies the igloo's settings, takes the `base` snapshot (what Reset goes back to) and
marks the igloo running. An agent
that does not answer within a minute puts the igloo in error.

## Starting and stopping igloos

`POST /api/igloos/{id}/start` and `/stop` answer at once with the igloo in `starting` or
`stopping`, and do the work in the background. A stop asks the agent to flush the disks,
then shuts the container down, forcing it after 30 seconds, and the igloo is `stopped`.
A start starts the container and waits up to a minute for the agent to answer, and the
igloo is `running`. A failure puts the igloo in `error` with the reason.

An igloo's status is its lock: an action begins only from the status it expects
(`running` for a stop, `stopped` for a start), checked in the same database update that
moves it, so two requests on any Iglu instances never both act. Starting an igloo that
is already starting or running, or stopping one that is stopping or stopped, changes
nothing; any other status is refused with 409. If Iglu stops part way through, the
igloo stays in its transitional status until the recovery pass puts it in `error`
after 15 minutes.

Owners act on their own igloos. Admins with `igloos.control` act on igloos of people in
their part of the organisation, after a sign-in in the last 10 minutes; `igloos.read_all`
lets them see those igloos. Each start and stop is an `igloo.start` or `igloo.stop`
audit entry and an igloo event.

Send an `Idempotency-Key` header to make a retry safe: for 24 hours the same key from
the same person returns the first answer instead of acting again. A key reused for a
different action or igloo is refused with 422.

`POST /api/igloos/{id}/restart` stops a running igloo and starts it again. Every start
first gives the container the processors, memory and docker its settings ask for, so a
restart is when smaller limits take effect: when an owner's access shrinks, the reconcile
loop lowers the igloo's settings at once but leaves a running container as it is, and
tells the owner once that a restart is needed (an `igloo.restart_needed` notice and a
`restart_needed` reconcile entry). The disk is never made smaller, because Proxmox can
only grow a disk; a lower disk limit holds for new igloos.

## Save points

A save point is a Proxmox snapshot of the igloo's disk: files, installed tools and
configuration, not running programs (a [virtual machine](vm-igloos.md#saving-with-programs-running) can keep
those too, if a policy says so). `base` is taken after the first configure and is
what Reset goes back to. Named save points are `save-<UTC time>` with an optional note;
the owner's `saving.save_points_max` caps how many an igloo keeps (0, the default,
allows none). A policy can switch off taking save points and going back to them
(`features.snapshots`) and Reset (`features.reset`); both are on unless one does. Iglu itself
takes autosaves (`auto-…`), when it stops an igloo or on the schedule in
`saving.autosave_interval_hours`, and forensic snapshots (`forensic-…`), when one is
[quarantined](operations.md#quarantine).

- **Snapshot** (`POST /api/igloos/{id}/snapshot`): the agent flushes the disks, then
  Proxmox takes the snapshot. On a running igloo it is crash-consistent.
- **Delete** (`DELETE /api/igloos/{id}/save-points/{name}`): named saves and autosaves
  only. `base`, forensic snapshots, snapshots taken outside Iglu and everything of an
  igloo on legal hold are kept.
- **Restore** and **Reset** (`POST …/restore` with a name, `POST …/reset`): need
  `confirm: true`; without it the answer lists the save points that would go. Proxmox
  on ZFS can roll back only to the most recent snapshot, so Iglu deletes the save
  points taken after the target first, on every storage alike. A running igloo is shut
  down first, then started again with its current settings pushed to the agent. Iglu
  refuses if a later snapshot is one it keeps.

While Iglu works the igloo is `saving` or `restoring`, and other actions wait.

## Rules that save and stop igloos

The reconcile loop saves and stops a running igloo, without anyone asking, when its
owner is suspended, when it reaches its maximum lifetime (`igloos.max_lifetime_days`,
counted from when it was made), or when the template version it was built from has been
blocked for longer than `igloos.blocked_template_grace_days` (default 14). The owner is
warned once a day before the lifetime ends, and once when the template is blocked. Iglu shuts the igloo down, takes an autosave (`auto-<time>`) of the stopped disk,
keeps the newest three autosaves (older ones are deleted and audited, unless the igloo
is on legal hold) and leaves the igloo `saved`, audited as `igloo.park`.

A saved igloo starts again like a stopped one, unless its owner is still suspended or
its lifetime is over, or its template is blocked past the grace period: then the start
is refused with 409 `owner_suspended`, `expired` or `template_blocked`.

An igloo that stays saved for long moves to [the archive](archive.md), if you turned that on.

`identity.suspended_delete_days` (default 14, seeded from `SUSPENDED_DELETE_DAYS`) after
a person is suspended, their igloos are deleted, except those on legal hold. Idle stop waits for the workspace proxy, which is what records activity.

## Deleting igloos

`DELETE /api/igloos/{id}?confirm=<name>` needs the igloo's name typed. Iglu renames the
container `iglu-deleting-<short id>` first, stops it, deletes it with every snapshot,
releases its address (which then cools down for 10 minutes) and removes the igloo's
record and events; the `igloo.delete` audit entry stays. If Proxmox fails part way the
igloo ends in `error` and deleting it again finishes the job; a container named
`iglu-deleting-…` on the cluster is one such leftover. Igloos on legal hold can't be
deleted. Owners delete their own; admins need `igloos.delete_any` and a recent sign-in.

## Bind mounts, snapshots and backups

Checked against the Proxmox VE 9 container documentation:

- `vzdump` never backs up the contents of bind mounts, so drive contents are not in igloo
  backups. They stay on the file servers they come from.
- Snapshots (save points) cover the container's own volumes only. Bind mounts are not
  managed by the storage layer, so their contents are never in a save point; Iglu also
  marks drive mounts `backup=0` (§8.5), which keeps them out of the snapshot check.
  Iglu's tests run against a simulated Proxmox: confirm on your cluster that a snapshot
  of a container with a drive attached succeeds before relying on it.
- Migration: a bind mount must be marked `shared=1` to move with the container, which
  only says the path exists on every node; Proxmox does not copy it.

## Mock mode

In mock mode (`IGLU_MOCK=1`) Iglu uses an in-memory Proxmox with one node (`pve-mock`),
a ZFS storage (`local-zfs`) and a template container `9000`, registered as template
`base` version `2026.12.1`. Its tasks take 0.3 seconds.
