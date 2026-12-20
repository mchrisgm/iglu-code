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

Barriers are listed and made with `GET/POST /api/admin/barriers`, read and
changed with `GET/PATCH /api/admin/barriers/{id}`. Creating or changing one is a
governed change (see [change approval](change-approval.md)) and keeps a version
for roll back. To stop a barrier applying, switch it off (`enabled: false`).
There is no delete, so its history stays.

## Where barriers apply

Iglu checks a barrier wherever one person reaches another or their igloo:

- An admin on one side who opens, controls or reads the logs of an igloo owned by
  someone on the other side finds no such igloo, unless a crossing between them is
  in force. The attempt is recorded and audited as `barrier.blocked`.
- The admin people list and the person search for roles hide people across a
  barrier.
- Access requests never go to a group owner or helpdesk member across a barrier.
- Adding someone to a group that puts them on both sides of a barrier is refused,
  naming the barrier. Someone with `barriers.manage` who may also manage the group's
  members can add them anyway by giving a reason (`barrier_override_reason`); the
  override is audited, and the person can then share with neither side.

People with `barriers.exempt`, such as the compliance team, are never stopped.

## Wall crossings

In a crossing-required barrier, two people on opposite sides can work together
through a time-boxed crossing:

1. Someone asks for one with `POST /api/me/barrier-crossings`, naming the other
   person by email address or sign-in name, a reason and 1 to 30 days. Someone with
   `barriers.manage` can ask on another person's behalf with
   `POST /api/admin/barrier-crossings`.
2. People with `barriers.cross_approve` are told, and approve or reject it
   (`POST /api/admin/barrier-crossings/{id}/approve` or `/reject`). Neither person in
   the crossing may decide it.
3. An approved crossing lets the two meet for its days, then ends by itself. It can
   be ended early with `/revoke`.

The crossings register (`GET /api/admin/barrier-crossings`) lists every crossing,
and `GET /api/admin/barrier-crossings/export` downloads it as CSV. A barrier in
block mode cannot be crossed.
