# Information barriers

Information barriers (spec §5.9) keep two sets of teams apart, such as research
and trading. People with `barriers.manage` (the built-in `compliance` role) define
them; everyone else, admins and auditors included, cannot see them.

## A barrier

A barrier has a name, a description, an owner, two sides of groups and a mode:

- **block**: people on opposite sides never meet in Iglu.
- **crossing required**: they meet only through an approved, time-boxed crossing.

A person's side comes from every group they count as a member of: groups they
were added to, groups linked to their Entra groups or GitHub teams, and every
group above those. A group can be on only one side of a barrier, and a group a
barrier names cannot be deleted until it is taken out of the barrier.

Nobody can step off a side by unlinking a sign-in account. An admin unlinks a
Microsoft account, and a GitHub account whose teams put the person on a side, with
**Unlink…** under Admin → Users.

Barriers are listed and made with `GET/POST /api/admin/barriers`, read and
changed with `GET/PATCH /api/admin/barriers/{id}`. Creating or changing one is a
governed change (see [change approval](change-approval.md)) and keeps a version
for roll back. To stop a barrier applying, switch it off (`enabled: false`).
There is no delete, so its history stays.

## The page

**Admin → Barriers & crossings** (shown to `barriers.manage` or
`barriers.cross_approve` holders) lists every barrier, the crossings register with
approve, reject and revoke, a CSV download of the register, and the attempts barriers
stopped in the last 30 days. Each barrier's page shows its mode, owner, the people on
each side (and anyone on both), what it cuts off, its crossings and its stopped
attempts, with a History tab for its versions and roll back. People ask for a crossing
from **Profile → Information barriers**. An igloo or project reached through a crossing
carries a "Wall crossing until …" badge on its page.

In mock mode Iglu seeds the barrier "Research and Trading" owned by quinn, with an
approved two-week crossing between bob and pete.

## Where barriers apply

Iglu checks a barrier wherever one person reaches another or their igloo:

- An admin on one side who opens, controls or reads the logs of an igloo owned by
  someone on the other side finds no such igloo, unless a crossing between them is
  in force. The attempt is recorded and audited as `barrier.blocked`.
- The same holds for every other admin route about a person, their igloo or their
  site: inspecting a site, the file viewer, forensic and personal-data exports,
  overrides and merging accounts all answer "there is no such". Actions that only
  contain or take access away still work: signing out, suspending, revoking
  sessions, removing from a group, quarantine, legal hold, and narrowing,
  suspending or revoking a site.
- The admin people list and the person search for roles hide people across a
  barrier, and the Live console, the capacity page's queue, top people and idle
  igloos, a team's running igloos and Admin → Hosting leave out what they own.
- A node's igloos and the quarantine list still show that an igloo is there, since
  someone has to move or release it, with "Hidden by an information barrier" for its
  name, owner and reason. The log tails and the audit log are not filtered: they are
  the record, and need their own permissions.
- A collaborator on a project may not stand across a barrier from its owner: adding
  one is refused, and one who comes to stand across it loses the project. Two
  collaborators across a barrier from each other do not see each other on the
  project's page.
- Nobody is [invited into an igloo](collaboration.md) across a barrier, and two guests with a barrier between them are not in one
  session: the second cannot be invited. When a barrier comes to stand between people in a session, the guest is out within a minute.
- Access requests never go to a group owner or helpdesk member across a barrier.
- Data access requests are not sent to a source owner or manager across a barrier:
  they are not told, do not see it and cannot decide it.
- Adding someone to a group that puts them on both sides of a barrier is refused,
  naming the barrier. Someone with `barriers.manage` who may also manage the group's
  members can add them anyway by giving a reason (`barrier_override_reason`); the
  override is audited, and the person can then share with neither side. In the
  dashboard, the **Add people** dialog asks them for the reason after the
  refusal.
- Putting a group under a parent group, or linking it to an Entra group or GitHub
  team, is refused the same way when it would put one of the people it brings on
  both sides. The API takes the same `barrier_override_reason`; the dashboard does
  not ask for one here.
- A directory sync is never refused. Every 15 minutes Iglu tells `barriers.manage`
  holders and the barrier's owner about anyone newly on both sides, once per person
  and barrier.

People with `barriers.exempt`, such as the compliance team, are never stopped by
the checks between people above. Data sources are different (below).

## Data sources

A data source's [barrier side](data-sources.md) names a group. The source is then on
that group's side of every enabled barrier that has the group, or a group above it,
on a side. A person on the other side, or on both sides, is never entitled to it,
in either mode: it is not listed for them, and requests, owners' grants, approvals,
attachments and credentials are refused. An approved crossing and `barriers.exempt`
do not lift this, and the approver's own side does not matter. Someone who moves to
the other side loses the source in their running igloos at the next reconcile, and
a mounted drive is closed. The check covers the igloo's owner only. A group that is
a source's barrier side cannot be deleted until the source has another side, and each
change of a source's side is in the audit log.

## Watching a barrier

- `GET /api/admin/barrier-events` lists the attempts barriers stopped in the last 30
  days, newest first, and `?barrier=<id>` narrows it to one barrier.
- When someone is stopped more than three times in a day, everyone with
  `barriers.manage` gets an `alert.barrier_attempts` notice. The limit is in the
  [anomaly rule](alerts.md) **Information barrier attempts**.
- `GET /api/admin/barriers/{id}/members` lists who is on each side and who is on
  both. When a barrier is created, changed or switched on while people are on both
  sides, compliance and the barrier's owner get a `barrier.report` notice naming
  them, and `barrier.report` is audited. Those people can share with neither side
  until their groups change.

## What was shared before

When a barrier comes to stand between an owner and people they had already shared with,
it applies at once: those people can no longer open the site or project, or use the data
source. Iglu does not change what the owner set up, so it opens again if the barrier is
switched off, the groups change or a crossing is approved.

Iglu works out what a barrier cuts off when it is saved, and again every 15 minutes:

- hosted sites whose audience names them, or a group of theirs, or the whole firm;
- projects they collaborate on;
- data sources with a barrier side that they hold a grant for, or have attached. A
  policy rule alone is not listed: it gives nobody across the barrier the source.

**Cut off by this barrier** on the barrier's page
(`GET /api/admin/barriers/{id}/suspended`) lists each with its owner and the people it is
kept from, until it no longer crosses. When something new is found, its owner gets a
`barrier.suspended` notice, compliance and the barrier's owner get one `barrier.report`,
and `barrier.report` is audited. Holders of `barriers.exempt` are not listed, except for
data sources.

## Team templates

A barrier hides a [team template](team-templates.md#using-one) from everyone on the other side of its
authors' groups, and a crossing does not open it.

## Wall crossings

In a crossing-required barrier, two people on opposite sides can work together
through a time-boxed crossing:

1. Someone asks for one with `POST /api/me/barrier-crossings`, naming the other
   person by email address or sign-in name, a reason and 1 to 30 days. Instead of a
   person they may give the link to one igloo, hosted site or project; the crossing
   then opens only that, and only for them. There is no crossing to a data source: a
   barrier never lets one across. Someone with
   `barriers.manage` can ask on another person's behalf with
   `POST /api/admin/barrier-crossings`.
2. People with `barriers.cross_approve` are told, and approve or reject it
   (`POST /api/admin/barrier-crossings/{id}/approve` or `/reject`). Neither person in
   the crossing, or the owner of what it opens, may decide it.
3. An approved crossing lets the two meet for its days, then ends by itself. It can
   be ended early with `/revoke`.

Where several barriers stand between two people, each needs its own crossing: ask,
and once that one is approved, ask again for the next. A block barrier among them
cannot be crossed, so no crossing is accepted.

Access reviews over everything list each crossing in force for compliance to keep or
revoke (see [change approval](change-approval.md#access-reviews)).

The crossings register (`GET /api/admin/barrier-crossings`) lists the crossings that
wait for a decision and then the newest, at most 500 in all.
`GET /api/admin/barrier-crossings/export` downloads every crossing there is as CSV. A barrier in
block mode cannot be crossed.
