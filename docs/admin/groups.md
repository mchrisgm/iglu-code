# Groups

Iglu's own groups collect people so that roles, scopes and (later) policies can be
given to many people at once (spec §5.1). They sit beside the Entra groups and
GitHub teams people sign in with, and can be linked to them.

## Finding a group

**Admin → Groups** lists the groups you can read: every group with `groups.read`
for the whole organisation, the groups in your cost centres or scope with a
narrower role, and the groups you own (and those below them) if you have no role.
Search by part of a name or a cost centre. Each row shows the cost centre, the
groups it sits under, how many groups are below it and who owns it. `Everyone` is
built in: it holds every person and cannot be changed.

## A group's page

A group's page shows its kind, cost centre, owners, the groups it sits under and
the groups below it (each a link), and the Entra groups or GitHub teams it is
linked to. **Members** lists every person in the group and how they are in it:

- **Added by** a named admin or owner, and when that membership ends if it does.
- **Through** a linked Entra group or GitHub team.
- **In** a group below this one: members of nested groups are members here too.

One person can be in a group in more than one way; each way is listed.

Adding, importing and removing members from these screens comes next. Until then
use the API: `POST /api/admin/groups/{group}/members` and
`POST /api/admin/groups/{group}/members/import` (see `api/openapi.yaml`).
