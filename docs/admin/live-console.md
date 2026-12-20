# Live console

Admin → **Live** shows every igloo as it runs (spec §19.5). It needs the
`ops.live.view` permission, which the built-in **helpdesk** role (and the roles built on
it) holds. A role limited to some cost centres or groups shows only the igloos of the
people inside them.

The page itself arrives in a later release; this describes the data behind it, which is
available now.

## What it shows

Each igloo has its status, owner, kind, template and version, node, address, uptime and
time since its owner last used it, and while it runs: CPU (share of its cores), memory,
network in and out (bytes a second), and disk (share used), with the last ten minutes of
CPU and memory.

The header has each Proxmox node (CPU, memory, disk, igloos running), the provisioning
queue, each background worker's health (ok, failing or silent), egress requests refused
in the last minute, and sign-ins in the last hour.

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
  hidden), and an event when an igloo changes status. The page subscribes to the topics
  `igloos`, `host` and `events`; alerts and logs arrive with their features.
- **Server-Sent Events** `/api/admin/live/stream`, when a proxy blocks WebSockets.
- **Polling** `GET /api/admin/live/snapshot` every 5 seconds, when neither works.

A person may have 10 consoles open and everyone together 100; more are refused until
one closes. Each connection checks every minute that its session and permission still
hold, and closes when they do not.

If a reverse proxy sits in front of Iglu, let it upgrade WebSockets on `/api/admin/live`
and not buffer `/api/admin/live/stream` (Iglu sends `X-Accel-Buffering: no` for nginx).

## Audit

Opening the console is recorded once per session as `live.open`, with what the role
reaches. Watching it is not logged line by line ([Audit events](../audit-events.md)).
