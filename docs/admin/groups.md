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

## Adding and removing members

If you hold `groups.members.manage` for the group, or own it, its page has
**Add people**. Paste sign-in names, email addresses or GitHub logins (one per
line or separated by commas), or pick a CSV file whose first column holds them;
a header row is skipped. Choose an end date if the memberships should stop.

**Preview** shows each entry and what will happen to it: who it adds, who is a
member already (they get the new end date), and what is skipped because it
names someone twice, matches nobody who has signed in to Iglu, or matches more
than one person. **Add** then adds the people who matched. Adding people to a
group that holds a role also needs what giving that role needs.

**Remove** on a member added by hand ends that membership at once. People who
are members through a link or a group below are removed there, not here.

Built-in groups have no members to manage.
