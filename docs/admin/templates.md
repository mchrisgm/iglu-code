# Template versions

An igloo is cloned from a template, and a template is rebuilt from time to time, so
each build is a **version** (`base 2026.12.1`). Every igloo remembers the version it
was built from. Registering a build is covered in
[Proxmox](proxmox.md#templates-and-enrolment).

## Seeing the versions

`GET /api/admin/templates` lists every version of every template, newest build first,
with its status, its container on Proxmox, when it was built, the agent inside it and
how many igloos were built from it. It needs `policies.read`, because policy editors
choose templates in `igloos.allowed_templates`.

## Current, deprecated and blocked

| Status | New igloos | Igloos already on it |
|---|---|---|
| `current` | allowed | nothing changes |
| `deprecated` | allowed, with a warning | nothing changes |
| `blocked` | refused | the owner is warned, and after `igloos.blocked_template_grace_days` (default 14) the igloo is saved and stopped and cannot start until it moves to a newer version |

Set it with `PUT /api/admin/templates/{template}/versions/{version}/status` and a body
such as `{"status": "deprecated"}`. It needs `catalog.templates.manage` and a sign-in
from the last few minutes, and is audited as `template.status` with the status before
and after.

The grace period counts from the first time a version was blocked. Marking it
`current` or `deprecated` again ends it, and blocking it later starts a new one.

New igloos take the newest build of a template. If that build is blocked they are
refused, so block an old version, not the newest one, unless you mean to stop new
igloos from that template.
