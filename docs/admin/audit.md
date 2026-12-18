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
`Unreadable #` and the start of their ID.

## Exporting

`GET /api/admin/audit/export?format=csv` (or `json`) downloads every event the same
filters match, oldest first. In CSV, a cell that would start a spreadsheet formula
is prefixed with `'`. Each export is itself recorded as `audit.export`.

## Checking the chain

`GET /api/admin/audit/verify` recomputes every event's hash in order and answers
`{"ok": true, "checked": n}`, or `ok: false` with `broken_at`, the first event that
was changed, removed or reordered. Everything from there on can no longer be trusted.

## The nightly check

At about 03:00 UTC Iglu checks the whole chain, as `/verify` does, and records the
result as `audit.verify`. With several instances, the first one to get there does the
check and the others find it done. A break is recorded as `failure` with `broken_at`,
and logged as an error. An alert to admins follows once notifications are built
([#119](https://github.com/mchrisgm/iglu-code/issues/119)).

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
