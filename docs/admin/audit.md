# The audit log

Iglu records what people and Iglu itself do in one tamper-evident log (spec §21).
The actions are listed in [audit-events.md](../audit-events.md).

## Who can read it

| Permission | Lets you | Held by |
|---|---|---|
| `audit.read` | Search the log and check the chain. | auditor, command auditor, compliance, privacy officer |
| `audit.export` | Download it as CSV or JSON. | auditor, command auditor |

## The Audit log screen

Admin → **Audit log** shows the events newest first. The filters live in the page
address, so a search can be bookmarked or sent to a colleague. Dates are your local
days, and the **To** day counts in full. Each event folds away its roles, sign-in
provider, session, address, browser, request ID and details. **Show older events**
loads the next 50. **Export CSV** and **Export JSON** download everything the current
filters match; they appear only with `audit.export`. **Check the chain** runs the
verification below and says what it found.

![Audit log on a desktop](../screenshots/audit-desktop.png)

## Searching

`GET /api/admin/audit` returns the newest events first, 50 at a time (`limit` up to
200). Pass the `next_before` of one page as `before` to get the next. Filters, all
optional and combined:

- `actor`: the user ID of who acted; `actor_upn`: their Microsoft sign-in name.
- `action`: an action or its start, such as `group.` or `auth.login`.
- `target_type` and `target_id`.
- `outcome`: `success`, `failure` or `denied`.
- `from` (inclusive) and `to` (exclusive), as RFC 3339 times.
- `q`: text found anywhere in the event's details, any case.

Names, addresses and browsers are sealed with each person's own key. Once that key
is deleted (erasure, §21.1) the person shows as `Former user #` and the start of
their ID. The chain still verifies. If the keyring no longer holds the key that
sealed a person's data key, their events are still listed, with the person shown as
`Unreadable #` and the start of their ID. What such a person does from then on is
still recorded, without their name, address and browser, and the server log says
`audit.key_unreadable`: put the lost key back in `IGLU_ENC_KEYS`.

## Exporting

`GET /api/admin/audit/export?format=csv` (or `json`) downloads every event the same
filters match, oldest first. In CSV, a cell that would start a spreadsheet formula
is prefixed with `'`. Each export is itself recorded as `audit.export`.

## Checking the chain

`GET /api/admin/audit/verify` recomputes every event's hash in order and answers
`{"ok": true, "checked": n}`, or `ok: false` with `broken_at`, the first event that
was changed, removed or reordered. Everything from there on can no longer be trusted.

`iglu-admin verify-audit` does the same from the host, for when Iglu is down or you do not want
to rely on it: after restoring a backup, or when you suspect the server itself. It exits with 1
when the chain is broken.

## The nightly check

At about 03:00 UTC Iglu checks the whole chain, as `/verify` does, and records the
result as `audit.verify`. With several instances, the first one to get there does the
check and the others find it done. A break is recorded as `failure` with `broken_at`,
logged as an error, and sent as a critical notification to everyone whose role gives
`audit.read` or `alerts.read` for the whole organisation (see
[Notifications](notifications.md)).

## Copying the log to a file

Set `AUDIT_LOG_FILE` to an absolute path, such as `/var/log/iglu/audit.jsonl`. Iglu
writes each new event there within about five seconds, as one JSON line:

```json
{"id":42,"ts":"2026-12-18T14:38:52.1Z","actor_user_id":"05bf…","actor_roles":["auditor"],"auth_provider":"microsoft","session_id":"849c…","action":"auth.login","target_type":"user","target_id":"05bf…","outcome":"success","request_id":"cce8…","details":{},"prev_hash":"…","hash":"…"}
```

- Lines hold user IDs but no names, addresses or browsers. Those are sealed in the
  database so that erasing a person (§21.1) leaves no readable copy anywhere. Use the
  Audit log screen or the export to see names.
- At the first write of a new UTC day the file is renamed with the old day's date,
  such as `audit-2026-12-18.jsonl`, and a new one is started. Remove old files with
  your SIEM's own retention.
- After a restart Iglu carries on from the last line it wrote. If there is no file
  yet, it copies the whole log first.
- The file is created readable by the Iglu user only (`0600`).
- Give each Iglu instance its own path. Two instances writing one file would copy every
  event twice.

## Retention and archives

Events are kept for the setting `privacy.retention_audit_days` (Settings → Privacy &
records; default 2555, about 7 years; at least 30; `AUDIT_RETENTION_DAYS` seeds it at
the first start). When `AUDIT_ARCHIVE_DIR` is set, the nightly privacy purge job
(see [Privacy and records](privacy.md)) also purges expired events, but only after it
has checked the chain and found it whole. A broken chain is
evidence, so nothing is removed until someone looks at it. One night handles at most
100,000 events, and the rest wait for the next night.

1. The expired events are written, with every stored field, to a new file in the
   folder, `audit-archive-<first id>-<last id>.jsonl` (`0600`), and synced.
2. In one transaction, Iglu records an `audit.checkpoint` event and deletes the
   events. The event holds the last purged event's ID and hash, the count, and the
   archive's name and SHA-256, signed with a key only Iglu holds. Deletion goes
   through the `audit_purge` database function. It refuses anything a checkpoint does
   not cover, and anything newer than 30 days.

From then on, verification starts at the newest checkpoint. The first remaining event
must link to the hash the checkpoint names, and the checkpoint's signature must hold.

Archive files keep their own chain. Check them on any machine:

```sh
iglu-admin verify-audit-archive /var/lib/iglu/audit-archive/audit-archive-*.jsonl
```

For each file it prints the count, the hash its first event links to and its last
hash. The first file's link is all zeros, and each later file links to the last hash
of the file before. The newest file's last hash is the `last_hash` of the newest
checkpoint. Exit code 1 means a file is broken.

Back up the archive folder. It is the only copy of purged events, and their personal
fields stay sealed with each person's data key, so erasure (§21.1) still works on them.
With several instances, point `AUDIT_ARCHIVE_DIR` at shared storage, because any
instance may be the one that purges.
