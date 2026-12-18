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
