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

When a scan of a `current` version finds something with a fix available at the
severity in **Severity that deprecates a template version**
(`templates.vuln_block_severity`, default `critical`, seeded from
`VULN_BLOCK_SEVERITY`) or worse, Iglu marks the version `deprecated` and tells everyone
who may manage templates. A finding with no fix yet does not count, because a rebuild
would not remove it. Choose `none` to switch this off. Iglu never blocks a version by
itself, and never makes a deprecated version current again: both are an admin's
decision.
