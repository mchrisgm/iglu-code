# Live console

Admin → **Live** shows every igloo as it runs (spec §19.5). It needs the
`ops.live.view` permission, which the built-in **helpdesk** role (and the roles built on
it) holds. A role limited to some cost centres or groups shows only the igloos of the
people inside them.

## The page

- **Header**: first, whatever is halted: each emergency stop still running, with how many
  of its igloos are done, and each freeze in force, with its message and how much it
  covers. A freeze on named people shows only how many there are. Then one card per
  Proxmox node with its state (online, draining and how many igloos are left to move,
  maintenance, or what Proxmox calls it when it is not online), CPU, memory and disk bars
  and the igloos running there. The platform card has the igloos running against
  `capacity.max_running_igloos_global` (when one is set), the provisioning queue, open
  browser sessions, hosted sites up and down, egress requests refused in the last minute,
  sign-ins in the last hour and a dot per background worker (a hollow dot for silent, a
  square for failing, so state is not told by colour alone).
- **Igloos**: a table of every igloo you can reach, with each owner's primary group
  under their name. Sort by any column (click its header), search by name, owner or
  address, app or site name, and filter by status, group (any of the owner's groups),
  owner, template and node, or to igloos over 80% CPU, idle for more than 2 hours, hosting a
  site the whole firm can open, or with [alerts](alerts.md). Only the rows on screen
  are drawn, so a few thousand igloos scroll smoothly. On a phone the table scrolls
  sideways.
- **Details**: each row's **Details** button opens the igloo in a panel: its owner and
  group, template and node, charts of CPU, memory, network and disk I/O every 5 seconds
  from the igloo's agent for as long as the panel is open (when the agent does not answer,
  or the igloo is not running, the Proxmox charts for the last hour, day or week instead),
  disk usage by folder, the ports it listens on with the process behind each, and what
  happened to it. With `ops.logs.read_workspace` it also lists the 15 busiest processes
  over the last second (user, CPU, memory, and the command line with passwords, tokens and
  the igloo's secrets masked, cut to 120 characters); **Refresh** asks again. From
  there you can **Start**, **Stop** or **Save and stop** it (`igloos.control` for the
  owner, and a sign-in from the last few minutes), or **Message the owner**: they get a
  notice with your name and the text, linked to the igloo, and you are told if they muted
  these messages. Each action is in the audit log.
- **Sessions, data and sites in the panel**: who has the igloo open in a browser and in
  which app; each attached data source with the connections the broker counted this hour
  (PROD in red, and in words); and each hosted site with its state, audience, requests and
  errors this hour. With `ops.logs.read` a site also shows its last 20 requests (paths
  only, never query strings). **Inspect as admin** (`hosting.inspect`) and **Revoke**
  (`hosting.revoke_any`) ask for a reason, as on Admin → Hosting. **Legal hold**
  (`igloos.legal_hold`) puts the igloo on hold with a reason; **Remove legal hold** goes
  to a second admin first. **Duplicate**, **Transfer** and **Export** are there as well
  ([copying](copies.md), [handing over](transfers.md) and [exporting](exports.md) igloos).
  With more than one Iglu server, the open browsers, the Who has it open column and a
  site's last requests show only what one server has seen.
- **Events**: what happens while the page is open, newest first, each linked to its
  object: igloos changing status, new igloos, hosted sites going up or down, made, ended or
  expired, alerts, decided access, data and download requests, change requests, freezes,
  emergency stops, quarantines and legal holds. A role limited to some cost centres or groups sees
  the events about its own people, and freezes and emergency stops; change requests are
  for a role over everyone. The feed does not say who did it: that is in the audit log.
- The line under the title says how the page is connected (live, streaming or polling)
  and when the numbers were sampled. When Proxmox cannot be read it says so and keeps
  the last numbers.

- **Views**: **Columns** hides or shows columns (the name always shows). **Save view**
  keeps the current filters, sort and columns under a name, in this browser, up to 20;
  pick one from **View** to go back to it. **Export CSV** downloads the rows and columns
  on screen, with numbers in plain units (seconds, bytes, percent). A cell that starts
  with `=`, `+`, `-` or `@` gets a leading `'` so a spreadsheet does not run it.

An owner's **primary group** is the group they joined directly first; someone in groups
only through Entra or GitHub has the first of those by name. Built-in groups such as
Everyone are not shown.

## What it shows

Each igloo has its status, owner, kind, workspace apps, template and version, node,
address, uptime and time since its owner last used it, its GPUs, who has it open in a
browser, its attached data sources, its hosted sites as chips (audience icon, status dot
and name; a chip opens the site in a new tab with your own rights), and flags for
quarantine, legal hold, a template update, a blocked template and a failed setup. While it
runs: CPU (share of its cores), memory,
network in and out (bytes a second), and disk (share used), with the last ten minutes of
CPU and memory.

The strip at the top counts the open tunnels of the [iglu command](command-line.md), and an
igloo's drawer lists who reaches which port or site. It counts and lists the connections of
people's [own editors and terminals](local-editor.md) in the same way. **Close tunnel** and
**Close connection** there need `igloos.control`.

**Running jobs** counts an igloo's jobs that run now; point at it for their names.

The drawer also lists who is [invited into the igloo](collaboration.md) and joined, and as what. **Take out** removes someone until the
owner invites them again, and needs `igloos.control`. The audit log has it as `collab.remove`.

**Support access** in an igloo's drawer lets support staff look at its files, or open its
workspace after a second admin agrees ([sharing and support access](sharing.md#support-access)).

With `alerts.read`, the strip counts the [alerts](alerts.md) that are not closed by severity, and
an igloo's badge says how many it has, in the colour of the worst. Both open the list. The counts
follow what you may see on the Alerts page. Without `alerts.read` there is no trace of them.

For an igloo with a [graphics card](gpu.md), **GPU** says how many it has and how busy they are. On a shared
card that includes what other igloos do. A slice shows 0% while no program has it open, and otherwise no use, as `nvidia-smi` does not say it.

Open [desktops of Windows igloos](windows-igloos.md) are in the drawer too, with who looks at each. **Close desktop** needs `igloos.control`.

## How it is sampled

- Every 5 seconds at most, and only while someone has the console open, Iglu asks
  Proxmox once for every container (`GET /cluster/resources?type=vm`). It never asks
  about igloos one by one. Nodes and sign-ins are read once a minute.
- With no console open, nothing is sampled.
- If Proxmox does not answer, the console says the statistics cannot be read and tries
  again.

## Connections

The console keeps one live connection per tab:

- **WebSocket** `wss://<IGLU_BASE_URL>/api/admin/live`. On connect Iglu sends the
  snapshot, then only what changed every 2 seconds (every 15 seconds while the tab is
  hidden), and an event when an igloo or a site changes state or something is approved,
  frozen, stopped or quarantined (read from the audit log every 2 seconds). The page
  subscribes to the topics `igloos`, `host` and `events`, and with `alerts.read` to `alerts`. A
  client may also subscribe to the log topics (below).
- **Server-Sent Events** `/api/admin/live/stream`, when a proxy blocks WebSockets.
- **Polling** `GET /api/admin/live/snapshot` every 5 seconds, when neither works.

A person may have 10 consoles open and everyone together 100; more are refused until
one closes. People watching their own igloo's page are counted apart (10 each, 2,000
together), so they never keep an operator out. Each connection checks every minute that its session and permission still
hold, and closes when they do not.

If a reverse proxy sits in front of Iglu, let it upgrade WebSockets on `/api/admin/live`
and not buffer `/api/admin/live/stream` (Iglu sends `X-Accel-Buffering: no` for nginx).

## Logs

Six log sources follow on the same connection, from the moment of subscribing:

| Topic | What it carries | Needs |
|---|---|---|
| `logs:platform` | Iglu's own JSON log lines | `ops.logs.read`, granted globally |
| `logs:provisioning` | The platform lines whose event starts `provision.`: each step of building or updating an igloo, its start, finish and failure | `ops.logs.read`, granted globally |
| `logs:egress` | The egress proxy's allow and deny decisions (refusals are WARN), written at most 200 a second; the server keeps the last 10,000 in memory | `ops.logs.read`, granted globally |
| `logs:data` | Each data credential issued or refused (never its value), each connection through the egress proxy to an attached data source, and every minute how many new connections the igloo gateway counted to sources reached directly. At most 200 a second; the last 10,000 are kept in memory | `ops.logs.read`, granted globally |
| `logs:edge` | Each request to a hosted site: method, site, path without its query string, status, time taken and who asked (answers from 500 up are WARN). At most 200 a second; the last 10,000 are kept in memory | `ops.logs.read`, granted globally |
| `logs:audit` | Audit events as lines (actor, action, target, outcome; no IP or user agent) | `audit.read`, granted globally |

Add an igloo's id to follow only the lines about it, such as
`logs:egress:3f0c…`. For that, the permission may also come from a role scoped to the
igloo's owner, their group or their cost centre. For your own igloo it must be the whole
organisation: the lines can say who is looking into it.

A connection that asks for a topic its role does not grant gets one `error` message
(`forbidden`, with the topic) and nothing more for that topic. Each tick sends at most
400 new lines per topic; when more arrived, the message says how many were skipped, and
the history endpoints below fill the gap.

The server keeps its last 50,000 log lines in memory, and copies them to the
`platform_logs` table every 5 seconds, where they stay 7 days. Older pages:

- `GET /api/admin/logs/platform?until=&level=&q=&limit=`: newest first; without `until`
  from memory, with `until` from the table. `level` is a minimum (DEBUG, INFO, WARN,
  ERROR), `q` a case-insensitive search of the message, `limit` at most 1,000.
  `next_until` is set while more lines may exist. `event=provision.` gives the
  Provisioning source.
- `GET /api/admin/logs/egress?before=&until=&level=&q=&limit=`: egress decisions from
  memory, with `next_before`. Decisions over the 200-a-second limit are not kept.
- `GET /api/admin/logs/data` and `GET /api/admin/logs/edge`: the same for the Data and
  Edge sources.
- `GET /api/admin/logs/audit?before=&until=&q=&limit=`: the audit log as lines, with
  `next_before`.

Each takes `igloo=` for the lines about one igloo.

### The Logs section

Below the igloos, **Logs** shows the sources your role may read; pick one or both and
their lines are merged in time order. The section starts with each source's newest 200
lines, then follows new ones.

- **Pause** holds new lines (the count shows how many wait); **Follow** adds them and
  scrolls to the newest.
- **Level** shows that level and above; **Search** keeps lines whose message contains
  the text, in any case, and marks each match.
- **Jump to** reads the lines before a time, from the 7-day table, and pauses; **Follow**
  returns to now. **Load older** reads the page before the oldest line shown.
- **Wrap lines** wraps long lines instead of scrolling sideways.
- **Copy** and **Download** give the lines shown as JSON lines (one object per line, as
  Iglu wrote it, with its source). They appear only with `audit.export`.

The viewer keeps the newest 2,000 lines. When the page has fallen back to polling, it
reads the newest lines every 5 seconds instead of following them.

An igloo's drawer has the same viewer as **Logs about the igloo**, with only the lines
that name it, for people who may read them (see the table above).

### Logs inside an igloo

The drawer of a running igloo has **Logs inside the igloo** for people whose role gives
`ops.logs.read_workspace` for the whole organisation (the server checks the igloo's own
scope again). Choose the service: the Iglu agent, the code editor, the static site
server, a running job by its name, or a site or job by its unit (`iglu-site-NAME`,
`iglu-job-RUN`). A job's log has no times, so it can't be read from one. Type a reason
(10 to 500 characters) and, if you like, a time to read from; without one the session
starts with the last 200 lines. The igloo's agent then follows the service's journal,
with the igloo's secret values, tokens and passwords masked. A [Windows igloo](windows-igloos.md) has the Iglu agent's
log alone.

Each **Read logs** is one session of up to an hour:

- it is recorded as `workspace_logs.open` with its reason before any line is read;
- the owner gets a notice naming you, the service and your reason, which they cannot
  mute;
- with `forensics.export` you can tick **Security investigation**: the owner is not told,
  and the audit event says it was an investigation.

While reading you can pause and follow, filter by level, search, and wrap lines; **Copy**
and **Download** need `audit.export`, as on the console. A dropped connection ends the
session rather than reopening it, so each session has exactly one reason and one record.

## Owners' live view

An igloo's own page shows its owner the same live figures, from `/api/live`: a **Now**
row with processor, memory, network, disk and time running, refreshed every 2 seconds,
and a status that changes as it happens (the events list reads itself again when it
does). The server sends only the person's own igloos, with no host figures, node names
or addresses, and only the `igloos` and `events` topics. A job's log follows on the job's own page
instead. It counts against the same limit of 10 open views per person.
Watching one's own igloos is not audited. When the WebSocket cannot open, the page says
so and keeps its charts, which refresh every minute.

## Audit

Opening the console is recorded once per session as `live.open`, with what the role
reaches. Watching it is not logged line by line ([Audit events](../audit-events.md)).
