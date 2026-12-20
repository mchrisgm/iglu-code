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
