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
| Hosting | as Workspaces | `reconciler` is silent or failing; Proxmox calls fail often; a node is offline |
| Data access | | (its workers join when data sources arrive) |
| Git access | | `token-refresh` is silent or failing; GitHub or Azure DevOps calls fail often |
| Package downloads | the egress proxy is not listening | `egress-recheck` is silent or failing |
| Egress | the egress proxy is not listening | `egress-recheck` or `egress-usage` is silent or failing |
| Backups | | (its worker joins when igloo backups arrive) |
| Compute node 1…N | that node is offline | |

Every component is down while the database check fails. "Fail often" means at least 3
failed requests, and at least a quarter of them, over the last 5 minutes. Nodes are
numbered in the order of their names, so a node keeps its number until nodes are added
or removed.

The page is worked out at most every 15 seconds, however often it is asked for. It does
not reload itself, because a page that changes on a timer fails WCAG 2.2.1; reload it to
see the latest.

## Setting a state by hand

Someone with `status.manage` (helpdesk and admin hold it) can set a component's state,
with a short public message and an optional end time:

```sh
curl -X PUT https://iglu.example.internal/api/admin/status/components/egress/override \
  -H 'Content-Type: application/json' -H 'Origin: https://iglu.example.internal' \
  -b __Host-iglu=… \
  -d '{"state":"maintenance","message":"Firewall work until 14:00","expires_at":"2026-12-21T14:00:00Z"}'
```

`DELETE` on the same address clears it. Both are audited (`status.override_set`,
`status.override_cleared`) and need a sign-in from the last few minutes. The message is
public: never put a name, an igloo or an address in it. The screen for this comes with
incidents and maintenance posts.

## Coming next

Incidents and scheduled maintenance with 90 days of history, the Atom feed, the static
copy written every minute to `status.static_export_path`, `iglu-admin status post`, and
the header dot and incident banner in the app. The freeze, kill switch and scheduled
maintenance will set states by themselves when they exist.
