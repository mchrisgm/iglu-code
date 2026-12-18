# Notifications

Iglu tells people about things that need their attention inside the app (spec §22).
Each notice goes to one person, has a title, a short body, often a link to the screen
where they can act, and a severity: info, warning or critical. Email and Teams
delivery are not part of Iglu.

## What is sent, and to whom

| Kind | Sent to | When |
|---|---|---|
| `access_request.pending` | The owners of the requester's groups; when the requester is in no group that someone else owns, everyone whose role gives `access_requests.decide` for the whole organisation | A person asks for access |
| `access_request.decided` | The requester | Their request is approved (info) or denied (warning) |
| `role.activated` | Everyone holding the `admin` role (`roles.manage`), apart from the person who activated | Someone activates an eligible role |
| `alert.audit_chain` | Everyone whose role gives `audit.read` or `alerts.read` for the whole organisation | The nightly check finds the audit chain broken |

Roles count only while they are in effect: an eligible role reaches its holder only
while activated, and a role scoped to some cost centres or groups does not make its
holder a recipient of organisation-wide notices. People who are suspended or
offboarded get nothing.

More kinds arrive with the features that send them (igloo lifecycle, hosted sites,
expiry warnings and the others listed in spec §22).

## Muting

People can mute any kind that is not critical. A critical kind, such as the broken
audit chain alert, always arrives.

## API

All routes act for the signed-in person only.

| Route | What it does |
|---|---|
| `GET /api/notifications?limit=&before=` | Newest first, 20 by default and at most 100, with the unread count. `next_before` is set when the page is full: pass it as `before` for the next page. |
| `POST /api/notifications/read` | Marks the listed `ids` read, or every notice when no ids are given. Answers with the unread count. Ids that are not yours are ignored. |
| `GET /api/notifications/kinds` | Every kind, its label, whether it is critical and whether you muted it. |
| `PUT /api/notifications/kinds/{kind}` | `{"muted": true}` or `false`. 422 for an unknown or critical kind. |

A notice that cannot be stored is logged as an error; the change that caused it
stands.
