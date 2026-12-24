# Operations: freezes and the emergency stop

Admin → Operations holds the controls of spec §15.1. Everything on the page is audited,
and every change needs a sign-in from the last few minutes.

## Freezes

A freeze stops igloos in its scope from being created, started or resumed. Running
igloos carry on. Use it for maintenance. It needs `ops.freeze`.

- **Scope**: everyone, chosen groups (their members and members of groups below), or
  chosen templates.
- **Message** (one line, at most 280 characters) is shown to everyone signed in as a
  banner and on the status page, with the expected end if you give one.
- **Start**: leave it empty to freeze now, or pick a time to schedule it.
- **Reason** goes to the audit log (`ops.freeze`).

Lift a freeze, or cancel a scheduled one, from the list (`ops.freeze_lift`). Someone who
tries to start an igloo while frozen is refused with the message.

## Emergency stop

An emergency stop reaches every igloo with a container in its scope. It needs
`ops.emergency_stop` (the `admin` and `security` roles have it).

1. Choose the **scope**: every igloo, chosen groups, chosen templates, chosen people, or
   a Proxmox tag on the containers.
2. Choose the **mode**:
   - **Save and stop** takes a save point and shuts each running igloo down; it ends
     saved, and the owner can resume it once the freeze is lifted.
   - **Stop at once** stops each running igloo immediately. Unsaved work is lost.
   - **Cut the network** blocks all traffic but Iglu's own access to the agent. Igloos
     keep running, so they can be investigated.

   An igloo in error whose container still runs (a failed action can leave it up) is
   shut down or stopped too. It stays in error, and no save point is taken. If its node
   is offline the stop lists it as failed, since it may still run there.
3. Give a **reason** and press **Review the stop**. Iglu says how many igloos and people
   the stop reaches and what to type: `STOP ALL`, the tag, the one target's name, or
   `STOP 3 GROUPS` (and so on) for several.
4. Type the phrase and press the mode's button.

The stop works on ten igloos at a time. The page shows done, failed and remaining as it
goes, and lists any igloo that failed with the error. An igloo busy with another action
is waited for. If Iglu restarts during a stop, it carries on afterwards, and if
the server working on it is gone, another one takes the stop over after 15 minutes without
progress.

An igloo still being built when a freeze or stop begins is not started: it ends in error
with the freeze's message. It has no Proxmox tag yet, so a stop by tag does not count it: use
another scope when builds must stop too.

After a stop:

- **A freeze stays on** over the same scope (for people or a tag, over the people it
  reached) until you lift it under Freezes.
- **Each owner is told** with a notice they cannot mute. It does not include your reason.
- **The audit log** has one `ops.emergency_stop` event, and each igloo's own record
  (`igloo.park`, `igloo.hard_stop`, `igloo.stop` or `igloo.network_cut`) names the stop.
- **A network cut also ends open connections.** The node's `iglu-hostd` removes the
  igloo's connections from the node's table, so a session opened before the cut stops
  too. Without `iglu-hostd` on the node, new connections are refused but open ones
  last until they end. Open editor and terminal windows close within 30 seconds.
- **A cut igloo gets no secrets** and its owner can't delete it or go back to a save point
  or backup, so nothing in it is lost while you look. Secrets it already has stay.
- **A network cut lasts** until you press **Restore network** on the stop, with a reason
  (`ops.emergency_stop_restore`). The reconciler puts each igloo's normal firewall back
  within a minute. An igloo that another stop also cut stays cut until you restore that
  stop too, and a quarantined one until you release it. The page names them.

### From the host

When the web UI is down, run the stop on the Iglu host. It uses the database and
Proxmox directly, and needs `IGLU_DATABASE_URL`, `IGLU_ENC_KEYS` and
`IGLU_PVE_TOKEN_SECRET`, as the server does. Give it the server's `IGLU_HOSTD_*`
variables too, or a network cut run from here leaves open connections up:

```sh
iglu-admin emergency-stop --scope all --mode hard_stop --reason "Ransomware on a laptop"
```

Without `--reason` it asks for one before it asks you to confirm.

`--target` names a group, template or user id, or the tag; repeat it for several. The
tool says what the stop reaches and asks for the same phrase as the page, on stdin;
`--yes` skips that for scripts. It prints the progress every two seconds and exits 1 if
any igloo failed. The stop, its freeze and its audit event (with `via: iglu-admin` and
the host name, and no actor) are the same as from the page.

The API is `POST /api/admin/emergency-stop/preview`, `POST /api/admin/emergency-stop`,
`GET /api/admin/emergency-stop/{id}` and `POST /api/admin/emergency-stop/{id}/restore-network`.

## Defaults

**Admin → Settings → Security & monitoring → Kill switch and quarantine** sets the mode
the stop form starts on, the message of the freeze a stop leaves, whether a quarantine
also stops the igloo unless told not to, and whether a quarantined igloo counts toward
its owner's limit. Forensic bundles are written on the Iglu host only; there is no
setting to download one through the browser.

## Quarantine

Quarantine takes an igloo out of use while security looks at it. Security, helpdesk
(`igloos.control`) or an admin quarantines one igloo from its row in the live console
(**Quarantine** in the drawer), or every igloo of one person from **Operations →
Quarantine a person's igloos**. A reason is required. In order, Iglu:

1. cuts its network to everything but Iglu's agent, refuses its egress and ends the
   connections it already has open (needs [iglu-hostd](iglu-hostd.md) on its node);
2. empties its secrets and cached data credentials from tmpfs;
3. takes a `forensic-<time>` save point while it runs, and, if you ticked the box,
   stops it and takes a second one;
4. puts it on legal hold and marks it **Quarantined**.

From the first step on, nobody can delete the igloo, reset it or go back to a save point
or backup.

An igloo in the middle of something else (starting, saving, moving and so on) is cut off
at once and then waited for, up to ten minutes. If it has still not settled, the
quarantine answers that it is busy and the network stays cut: quarantine it again once it
has settled. Releasing it then gives the network back.

A step that fails is listed on the igloo's row and in the audit event; the quarantine
holds anyway. A failed firewall cut, secrets wipe or token revocation can be run again
(**Try again** on the Quarantine list, or quarantine it again). **Shut down** on a row shuts
down an igloo that was quarantined while running and takes a second save point. The owner sees "This igloo is under review by IT" and can't open, start,
delete or share it. It still counts toward their igloo limit unless you choose
**Exclude from quota**.

**Release** (security or admin, with a reason) makes the igloo saved, never running,
issues it a new agent token and keeps the forensic save points. **Destroy** deletes it,
and appears only once the legal hold is gone: **Remove legal hold** always waits for a
second admin's approval, even when change approval is off, and can't be an emergency
change.

**Files** (`forensics.export`) opens a read-only viewer of the igloo's home folder,
read through its agent, or from its disk by `iglu-hostd` when it is stopped (`pct mount`,
read, `pct unmount`; the forensic save point is taken first, because a mount can touch the
disk). Folders list up to 2,000 entries; symbolic links are shown and
never followed; a file shows its first 128 KB as text, or only that it is binary. Nothing
can be downloaded or changed, and each file opened is audited as `igloo.file_view`.
Without `iglu-hostd` on its node, a stopped igloo can't be viewed: its files are in the
forensic save points.

**Forensic bundle** (`forensics.export`, with a reason) writes a tar on the Iglu host in
`IGLU_FORENSIC_EXPORT_PATH`, never to the browser. It holds `manifest.json` (the SHA-256
of every file, the exporter, the reason and the signing key), `manifest.sig` (its
Ed25519 signature, base64, by the key that signs configuration bundles), and
`igloo.json` (settings and quarantine record), `save-points.json` (the forensic
snapshot references), `events.json` (its history, settings edits included),
`audit.json` (its audit events, egress denials among them), `egress.json` (allowed
egress per host and minute) and `connections.json` (the egress proxy's decisions for
it: host, port, why it was refused if it was, and a count for each minute). The proxy
writes them to the database once a minute, so the last minute may be missing, and
`privacy.retention_edge_logs_days` removes old ones; `egress.json` then holds hourly sums,
marked `hourly`. Past 500 destinations in a minute,
an igloo's further ones are counted together with an empty host. `jobs.json` holds the
igloo's jobs and every run of them, and `job-logs/<run>.log` each run's log, the newest
200 MB of them, with secrets masked. The logs are kept only in the igloo, so they are
read through its agent: from a stopped igloo they are missing here, and are in the
forensic save points under `/home/dev/.iglu/jobs`. The manifest's `not_included` names
each log that could not be read. `alerts.json` holds the [alerts](alerts.md) about the
igloo, with their evidence and what became of them. `command-events.json` holds the commands recorded in the igloo
([command audit](command-audit.md)), only when the person exporting is also a command
auditor (`command_audit.read`); the read is audited as `command_audit.read`. In
anyone else's bundle `not_included` says that it is missing and why. To check a bundle, verify `manifest.sig`
against `public_key` and compare each file's SHA-256 with the manifest.

The API is `GET /api/admin/igloos/{id}/files?path=`, `GET /api/admin/igloos/{id}/file?path=`, `POST /api/admin/igloos/{id}/forensic-export`, `GET /api/admin/quarantine`, `POST /api/admin/igloos/{id}/quarantine`,
`POST /api/admin/users/{id}/quarantine`, `POST /api/admin/igloos/{id}/release`,
`POST /api/admin/igloos/{id}/destroy`, `PUT /api/admin/igloos/{id}/quota-exclusion` and
`PUT`/`DELETE /api/admin/igloos/{id}/legal-hold`.
