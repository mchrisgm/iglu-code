# Status page

`/status` on Iglu's own address says whether Iglu is working, part by part (spec
§19.6). People check it before they call the helpdesk, and the firm's monitoring reads
the same thing from `/status.json`.

## Who can see it

With `status.public_on_lan` on (the default), anyone who can reach Iglu sees the page
and `/status.json` without signing in. Turn it off in Admin → Settings → System →
Status page to keep it to signed-in people; others get a page asking them to sign in,
and `/status.json` answers 401.

The page names only the components below and numbered compute nodes. It never shows
people, igloos, host names or addresses.

## Components and states

Each component is `operational` (Working), `degraded`, `outage` (Down) or
`maintenance`, shown as an icon and a word. The whole page takes the worst state of
any component.

| Component | Down when | Degraded when |
|---|---|---|
| Sign-in | the Entra readiness check fails | the `sessions` or `entitlements` worker is silent or failing; Entra or Graph calls fail often |
| Workspaces | the Proxmox check fails, or every compute node is offline | `provisioner` or `reconciler` is silent or failing; Proxmox calls fail often; a node is offline |
| Hosting | as Workspaces | `reconciler`, `site-lifecycle` or `site-health` is silent or failing; Proxmox calls fail often; a node is offline |
| Data access | | `reconciler`, which checks and delivers data sources, is silent or failing; calls to the secrets store fail often |
| Git access | | `token-refresh` is silent or failing; GitHub or Azure DevOps calls fail often |
| Package downloads | the egress proxy is not listening | `egress-recheck` is silent or failing |
| Egress | the egress proxy is not listening | `egress-recheck` or `egress-usage` is silent or failing |
| Backups | | `backup-jobs` is silent or failing; Proxmox calls fail often |
| Compute node 1…N | that node is offline | |

Every component is down while the database check fails. "Fail often" means at least 3
failed requests, and at least a quarter of them, over the last 5 minutes. Nodes are
numbered in the order of their names, so a node keeps its number until nodes are added
or removed.

The page is worked out at most every 15 seconds, however often it is asked for. It does
not reload itself, because a page that changes on a timer fails WCAG 2.2.1; reload it to
see the latest.

## History and uptime

Every minute, Iglu records each component's state. The page draws the last 90 days as a
bar per day, coloured by the worst state seen that day and grey where nothing was
measured, with the day counts written out for screen readers. Uptime is the minutes
not out over the minutes since the component was first measured; a minute Iglu did not
measure (because it was down) counts against it, except on the first day, which starts
when measuring did. Degraded and maintenance minutes count as up.

## Incidents and scheduled maintenance

Admin → Status page (permission `status.manage`) posts both. A post has a title, a
markdown body, the affected components, and a start; maintenance also needs an end. An
open incident sets its components to its impact (degraded or down) until someone
resolves it. Maintenance sets its components to maintenance between its start and end,
whatever the checks say, and ends by itself. Updates added to a post show under it, with
their time. A resolved post cannot be reopened; post a new one.

The page shows what is happening now, planned maintenance, and posts from the last 90
days. The body is rendered as markdown without raw HTML, `javascript:` or other unsafe
links, or images (an image becomes its alt text, so the page loads nothing from
elsewhere). Posts are audited (`status.incident_create`, `status.incident_change`).

The API is `GET` and `POST /api/admin/status/incidents` and `PATCH
/api/admin/status/incidents/{id}` (with `version`, any fields to change, `update` and
`resolve`).

## Setting a state by hand

Someone with `status.manage` (helpdesk and admin hold it) can set a component's state,
with a short public message and an optional end time:

```sh
curl -X PUT https://iglu.example.internal/api/admin/status/components/egress/override \
  -H 'Content-Type: application/json' -H 'Origin: https://iglu.example.internal' \
  -b __Host-iglu=… \
  -d '{"state":"maintenance","message":"Firewall work until 14:00","expires_at":"2026-12-21T14:00:00Z"}'
```

`DELETE` on the same address clears it. Both go through
[change approval](change-approval.md): with two approvers in Iglu, the state shows once
a second person approves it. To tell people something at once, post an incident instead;
an admin can also apply the state as an emergency. Both are audited (`status.override_set`,
`status.override_cleared`) and need a sign-in from the last few minutes. The message is
public: never put a name, an igloo or an address in it. Admin → Status page does the
same from a form, and lists the overrides in force (`GET /api/admin/status/overrides`).
**History** beside a component lists the states set for it, and can put an old one back.

An override wins over everything else; a post in force wins over the worked-out state.

## Feeds for monitoring

`/status.json` gives the same page as data: the overall `status`, each component with its
state, uptime and 90 days of history, and the `incidents` that are active, upcoming and past.
`/status/feed.atom` is an Atom feed with one entry per incident or maintenance, newest
change first, which a monitoring tool or a Teams channel can subscribe to. Both follow the
same rule as the page: anyone on the LAN while `status.public_on_lan` is on, otherwise only
people signed in.

## In the app

Everyone signed in sees a coloured dot in the header that links to `/status`. When anything
is not working, the word (Degraded, Down or Maintenance) sits beside it; on a phone the dot's
name says it to screen readers instead. While an incident is in force, a banner under the
header names the newest one, counts any others, and links to the page. Without an incident, the
banner announces planned maintenance from 15 minutes before it starts until it is over.

## A copy that outlives Iglu

Set `status.static_export_path` (Admin → Settings, a change that needs a second admin) to a
folder that another web server or a file share serves. Each minute Iglu writes three files
there: `status.html`, `status.json` and `feed.atom`. Each file is replaced whole, so a reader
never sees half of one, and nothing else in the folder is touched. Point the firm's bookmark
for "is Iglu working?" at that copy, and it keeps showing the last known status while Iglu
itself is down.

To tell people about an outage while Iglu is down, post to the copy from the Iglu host:

```sh
iglu-admin status post --dir /srv/iglu-status --title "Iglu is down" \
  --components sign-in,workspaces --impact outage < note.md
```

The markdown text comes from stdin. `--maintenance` with `--starts` and `--ends` (RFC 3339
times) posts planned work instead. Component ids are the ones `status.json` lists. The post
is checked as the admin screen checks it.

If Iglu's database answers, the post is stored there too and audited as
`status.incident_create`, so the copy Iglu writes next minute keeps it and you update or
resolve it in Admin → Status page. If the database does not answer, only the copy changes,
and the command says so: once Iglu is back it writes the copy again without that post, so
post it again in the admin screen then.

## Freezes

While a freeze for everyone, groups or templates is in force, Workspaces shows
`maintenance` with the freeze's message, unless something worse is already true. An
emergency stop leaves such a freeze on (see [operations](operations.md)). A freeze on
named people, which a stop by people or tag leaves, does not change the page.
