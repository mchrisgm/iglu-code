# Privacy and records

Iglu holds personal data: identities, activity and logs. These tools help the firm's
compliance team meet its GDPR and record-keeping obligations. They are tooling, not
legal advice: every retention period is a setting for compliance to confirm.

The [personal data inventory](../privacy.md) lists every table, setting and log that
holds personal data, with a records retention map and a DPIA template.

## Retention

Settings → Privacy & records sets how long each kind of data is kept:

| Data | Setting | Default | What it covers |
|---|---|---|---|
| Audit log | `privacy.retention_audit_days` | 2555 days (7 years) | Audit events, archived to `AUDIT_ARCHIVE_DIR` before deletion |
| Command events | `privacy.retention_command_events_days` | 180 days | Commands recorded by [command audit](command-audit.md) |
| Session recordings | `privacy.retention_recordings_days` | 180 days | Desktop recordings (comes with session recording, P2) |
| Egress and edge logs | `privacy.retention_edge_logs_days` | 90 days | The connection log, the per-minute record of the hosts each igloo connected to, hosted sites' request counts and viewer lists |
| Platform logs | `privacy.retention_platform_logs_days` | 7 days | Iglu's own log lines kept for the live console |
| Notifications | `privacy.retention_notifications_days` | 365 days | Every notification, read or not |
| Usage | `privacy.retention_usage_months` | 25 months | Each igloo's egress per hour, data source usage and credential issuances |
| Download and ticket metadata | `privacy.retention_downloads_days` | 2555 days | Download requests and decisions, purged once their files are gone, and the tickets of requests once closed |
| Inactive viewers | `privacy.retention_inactive_viewers_days` | 365 days | Accounts with no igloos, groups or roles, after their last sign-in or site visit |
| Suspended people | `identity.suspended_delete_days` + `privacy.pseudonymise_delay_days` | 14 + 30 days | Accounts suspended that long, once their igloos are gone |

Older egress counts are not deleted at once: the job sums them per igloo and hour and
drops the host names, except those of AI services, whose usage reports go back 13 months.

## The nightly purge job

Each night from `privacy.purge_hour` (UTC, default 02:00), one Iglu instance deletes
expired data in batches of 5,000 rows, up to a million rows per kind per night; the
rest waits for the next night. It skips anything tied to an igloo on legal hold, and
everything about a person who owns one.

Deleting a person's account deletes their identities, sessions, memberships,
notifications and their data key. Their audit entries stay, and the chain still
verifies, but they show `Former user #<short id>`. The job never deletes somebody whom
an [erasure](#erasure-requests) would refuse, such as the owner of a group or of a kept
full export, or a person recorded in an igloo on legal hold. They go once that is settled.

The job writes its report, the count per kind and the reason for any kind it left
alone, to the audit log as `privacy.purge`. The files of deleted desktop recordings go
within a few minutes of it.

## Subject access requests

A person with `privacy.manage` (the `privacy_officer` role; admins do not hold it) opens
Admin → Privacy, finds the person and chooses **Export personal data**. Iglu gathers a
zip, puts it in the download staging store (`storage.staging_path`; without one,
exports are refused) and starts the download. The link works once, within 24 hours, only
for whoever asked, and only while they hold `privacy.manage`; the file is deleted after
it. The zip holds:

- `export.json`: every section in full, machine-readable.
- `summary.html`: the same data as readable tables.
- `session_recordings/`: recorded desktops, when a command auditor agreed (see below).

It covers the profile, the invitation they came in with, identities, groups and groups
owned, roles and role activations, overrides, sessions, igloos and saved configurations,
requests they made or decided (access, change, data access, downloads and barrier
crossings), access reviews about or by them, data access grants, the names of their
secrets and data source sign-ins (never the values), AI policy acknowledgements, daily
usage, the connection log, notifications, hosted sites and sites visited, and every
audit event where they acted or were the target. The bundle lists what it leaves out and
why. Each export is audited as `privacy.export`,
and its download as `privacy.export.download`.

What the person typed in their igloos ([command audit](command-audit.md)) and the
recordings of their Windows desktops ([Windows igloos](windows-igloos.md)) are not in the
bundle unless a command auditor agrees. **Ask for commands** in the same dialog sends
them a request with your reason, and they answer in Admin → Command audit. A yes covers
your next export of that person within 7 days, and only that one. You cannot ask for
your own commands, and nobody answers a request they made or that is about themselves.
The person's own download from My data never holds them.

A bundle takes up to 1 GB of recordings, the newest first. A recording that shows someone
else as well, such as a colleague who gave support, is listed without its file. The files
are in the format of Apache Guacamole; its `guacenc` program turns them into video.

## Erasure requests

Admin → Privacy → **Erase** first lists anything that stops the erasure:

- an igloo on legal hold (a second admin must remove the hold);
- commands or a desktop that were recorded of them in someone else's igloo, such as one they helped with or
  handed over, while a legal hold on an igloo of its owner keeps the record;
- an igloo quarantined for an investigation;
- an igloo in use (its owner or an admin saves, transfers or stops it first);
- a [full export](exports.md#keeping-and-deleting) of an igloo of theirs, also a failed one, as Proxmox may have
  finished its file (delete it under Admin → Exports);
- the break-glass account;
- groups the person owns (give them another owner);
- projects the person owns, archived ones too (give them another owner with
  [Change owner](projects.md#changing-the-owner)).

With nothing in the way, Iglu suspends the person and deletes their igloos. Within a
few minutes of the last igloo going, it deletes their account and personal records,
destroys their data key so their audit entries show `Former user #<short id>`, and
writes a certificate of erasure to the audit log (`privacy.erase`). The certificate
lists what was deleted and what is kept under a retention obligation: the
pseudonymised audit log, and usage counts that carry only the bare user id. Their
download requests go with them, staged files first, and so do their decisions on other
people's requests; the audit log keeps both, pseudonymised. You cannot erase yourself.

## What each person sees

Every signed-in person has **Profile → Your data → My data** (`/my-data`). It shows how
many records Iglu holds about them in each section, the monitoring on each of their
igloos (command audit, session recording, and how often someone opened its workspace
logs), the retention periods above, and the data locations and privacy notice from
Settings → Privacy & records (`privacy.data_locations`, `privacy.notice_url`). **Download
my data** gives them the same zip as a subject access export, audited as
`privacy.export` with `self: true`.
