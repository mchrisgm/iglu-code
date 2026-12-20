# Languages and runtimes

Igloos install language and tool versions from Iglu's own **runtime store**, side by
side, and switch between them with mise (spec §12.22). Which versions exist is the
**runtime catalogue**, in Admin → Settings → Languages, tools & code quality →
Runtimes; which ones a person's igloos may use is the policy field `runtimes.allowed`,
with `runtimes.defaults` picked first and `runtimes.auto_patch` for patch releases.

This page grows as the feature does. Today the catalogue, its API and the statuses
below are there; importing artifacts into the store, checking upstream for new
versions, the admin page and installing in igloos follow (STATUS row 20).

## The catalogue

Each row is one version of a language (Python, Node.js, Java, Go, R, .NET, Rust) or a
tool (ruff, prettier, pre-commit, uv, Quarto, and the database CLIs `psql`, `sqlcmd`
and `mariadb`): its artifact in the store, the artifact's SHA-256 as checked against
upstream's published checksum, whether upstream's signature checked out, the
end-of-life date, notes, and how many igloos have it installed.

`GET /api/admin/runtimes` lists it for anyone with `policies.read`, so policy editors
can see what `runtimes.allowed` chooses from.

## Statuses

| Status | Meaning |
|---|---|
| `current` | Offered to igloos; the version to prefer. |
| `supported` | Offered to igloos. |
| `deprecated` | Still installed where it is, with a warning and its end-of-life date. |
| `blocked` | Not offered; igloos that have it get `runtimes.block_grace_days` (default 14), counted from when it was first blocked, before they switch to the nearest allowed version. |

A version arrives in the catalogue unpublished and is offered to no igloo. Marking it
`current` or `supported` **publishes** it. Admins with `settings.manage` change a
status with `PUT /api/admin/runtimes/{lang}/{version}/status`, with a recent sign-in;
publishing is audited as `runtime.publish`, blocking as `runtime.block` and anything
else as `runtime.status`.

Publishing and blocking will need a second approver once change approval (spec §13.1)
is in place; until then they apply at once.

## Mock mode

`make demo` fills the catalogue with Python 3.13.1, 3.12.8 (current), 3.12.7
(blocked), 3.11.11 (deprecated), Node 22.12.0 and 20.18.1, ruff 0.8.4, and an
unpublished Python 3.14.0. The checksums are made up.
