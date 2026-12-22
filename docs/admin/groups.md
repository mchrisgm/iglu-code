# Groups

Iglu's own groups collect people so that roles, scopes and (later) policies can be
given to many people at once (spec §5.1). They sit beside the Entra groups and
GitHub teams people sign in with, and can be linked to them.

## Finding a group

**Admin → Groups** lists the groups you can read: every group with `groups.read`
for the whole organisation, the groups in your cost centres or scope with a
narrower role, and the groups you own (and those below them) if you have no role.
Owners without a role reach it from the **Admin** link too, which then shows
only Groups. Owning counts only when you signed in with Microsoft, like roles.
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

## Quotas

Per-person limits stop one person taking too much; a group's **pooled quotas**
stop one team taking too much. Each is a cap on the group's running cores,
running memory, running igloos, total disk and GPUs, plus team templates and
hosted sites. An empty field means no pooled limit.

An igloo counts against its billing group and **every group above it**, so a
200-core limit on Technology also caps Quant Developers and Technology's other
groups. Running cores, memory and GPUs count running igloos only; disk counts
every igloo that is not archived, with what its save points take; hosted sites count every site not ended, and
a new site past that limit is refused rather than queued.

An igloo's billing group is the group whose policy gave its owner the most
cores. When no group's policy sets cores, it is one of the owner's own groups,
one with a pooled quota first; this is set when the igloo is made. Creating, starting
or resuming an igloo that would take any group up that chain past a quota waits
instead, and its owner sees "Waiting for team capacity: Technology is using 62 of 64
cores". Waiting requests get in first come, first
served as the team's igloos stop: while one waits, a later request for the same pool
waits behind it even if it would fit. The owner can cancel; a request still waiting
after **Capacity & queue → Queue timeout** (30 minutes unless changed) fails and
the owner is told.

**Running igloos** on the group's page lists the team's running igloos, longest
idle first, for its owners and people with `groups.read`. **Ask to finish** sends
the igloo's owner an in-app message with an optional note. When an admin turns on
**Settings → Igloos & resources → Team quotas → Group owners may stop idle team
igloos**, **Save & stop** saves and stops an igloo idle for longer than the time
set there (two hours unless changed), and tells its owner.

When a group has used 90% or more of a limit for an hour, its owners get a
notice, once a day for each limit. Iglu samples use every five minutes and keeps
30 days of it for the group page's history.

People with `groups.manage`, and the group's owners, set a group's quotas.
Changes go through change approval like any other admin change and keep a
version you can roll back to. Reading them needs `groups.read`, or owning the
group. `GET /api/admin/quotas` lists every group with quotas and its use now.

Open a group and choose the **Quotas** tab to see a bar for each limit, the
highest use in each hour over the last 30 days, and the running igloos.
**Change quotas** edits them, and **Changes to these quotas** shows their
versions. **Settings → Igloos & resources** lists every group with quotas. The
new-igloo dialog shows "Team: 48 of 64 cores in use" for the pool with the least
room, and a waiting igloo's card says what it waits for, with **Cancel** (a new
igloo) or **Stop waiting** (a start or resume). The Live console's **Group**
filter narrows it to one group's igloos.

## Adding and removing members

The groups list and each group's page give its member number. People
[invited](invitations.md) who have not signed in yet count towards it and are shown
apart, as "N not signed in yet"; they use no quota and appear in no usage figure.

If you hold `groups.members.manage` for the group, or own it, its page has
**Add people**. Paste sign-in names, email addresses or GitHub logins (one per
line or separated by commas), or pick a CSV file whose first column holds them;
a header row is skipped. Choose an end date if the memberships should stop.

**Preview** shows each entry and what will happen to it: who it adds, who is a
member already (they get the new end date), who is invited, and what is skipped
because it names someone twice, matches nobody who has signed in to Iglu, or
matches more than one person. **Add** then adds the people who matched. Adding
people to a group that holds a role also needs what giving that role needs.

An email address nobody has signed in with becomes a
[pending member](invitations.md), with the end date you chose, under the same
checks as **Invite by email**: you must own the group or hold
`users.preprovision` for it (without either, the address is skipped), and an
address that would cross an information barrier is skipped with the reason.

**Remove** on a member added by hand ends that membership at once. People who
are members through a link or a group below are removed there, not here.

Built-in groups have no members to manage.
