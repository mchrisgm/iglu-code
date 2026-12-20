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

## API

`GET /api/admin/live/snapshot` returns the snapshot (see `api/openapi.yaml`,
`LiveSnapshot`). It is the polling fallback of the console's live connection.

## Audit

Opening the console is recorded once per session as `live.open`, with what the role
reaches. Watching it is not logged line by line ([Audit events](../audit-events.md)).
