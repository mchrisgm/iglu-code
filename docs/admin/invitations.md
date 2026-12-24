# Setting people up before they sign in

An admin, a helpdesk engineer or a group owner can set a person up by email before
their first sign-in (spec §4.2). Their groups and roles are waiting for them, so the
first page they see already reflects their access.

## Who can invite

- `users.preprovision` (in `admin` and `helpdesk`) for the whole organisation: any
  group, and roles.
- The same permission for part of the organisation: only the groups it reaches, and at
  least one of them. No roles. An invitation that also holds a role, or a group outside
  that part, can be seen but not changed or revoked.
- A group owner, for their own group only: **Groups → the group → Invite by email**
  (`POST /api/groups/{id}/pending-members`). If the person already has an invitation,
  the group is added to it. The dialog also takes what they will mostly do, a welcome
  note and a GitHub login. **Remove** on a pending member's row takes the group off their
  invitation, and revokes it if nothing else is left in it.
- The same people can paste or upload many addresses at once with **Add people** on the
  group's page: addresses nobody has signed in with are invited into the group.

An invitation that gives roles goes through change approval when it is made. One that
gives only groups does too while **Membership changes need approval** is on. The
inviter's own limits apply: nobody can give a role they could not assign directly, and
roles need an email that matches the admin account rule (`ADMIN_UPN_PATTERN`) when it is
set. Groups on both sides of an information barrier are refused.

## Admin → Users → Invitations

The list shows each invitation's status (not signed in yet, signed in, expired,
revoked), what the directory said, its groups and roles, who invited them and when,
the start date and the last lookup. An open invitation can be edited, looked up again
or revoked, and **Copy invite message** gives a ready-to-paste note with Iglu's address,
how to sign in and the welcome note. Iglu sends no email.
Each ticked group has an optional date on which that membership ends; editing an
invitation keeps the dates already set. Each ticked role has a scope (the whole
organisation, some groups or some cost centres), shown on the invitation and kept when
it is edited.

When a [ticketing tool](ticketing.md) is connected, **Add to ticket** on the
person's page puts the same message as a comment on a ticket you already have, by its number.

## Importing a CSV file

**Import CSV** on the Invitations page (`POST /api/admin/pending-users/import`) takes a
header row and one person per row, at most 500. Columns: `email` (required), `groups`
and `roles` (names, separated by semicolons; roles hold for the whole organisation),
`persona`, `active_from` (YYYY-MM-DD), `expires_at` (YYYY-MM-DD, the end of that day
UTC, or a date and time), `github_login`, `note` (the welcome note the person reads; `welcome_note` means the same)
and `admin_note` (only admins see it).

```csv
email,groups,persona,active_from
jane.doe@firm.example,Analysts;Research,analyst,2027-01-06
```

**Check** looks each email up and shows each row as **Found in directory**, **Not found
yet** or **Conflict** (with what to fix), and changes nothing. Iglu invites the people
only when every row passes; the rows stay on screen afterwards until you choose
**Done**. A file that gives roles goes through change approval as a whole.

## The directory lookup

This is how it works with Microsoft as the [company sign-in](sign-in-oidc.md#make-it-the-company-sign-in).
[With another provider](#with-another-provider) Iglu looks elsewhere.

When you save, Iglu looks the email up in Entra (by sign-in name, mail and proxy
addresses) with your own sign-in, which needs the delegated `User.ReadBasic.All`
permission on the app registration. To look people up as Iglu instead, grant the
application permission `User.Read.All` and turn on
`identity.directory_app_lookup`. Only one member account (never a guest) counts.

- **Found in directory**: the invitation is tied to that account, and the first
  sign-in with it claims the invitation.
- **Not found yet**: email only. Iglu looks again daily. Meanwhile a Microsoft sign-in
  claims it only for a member account of the firm's tenant whose sign-in name or
  primary mail is that email, in one of `identity.allowed_email_domains`.
- **Lookup failed**: Iglu could not ask; it tries again daily.

### With another provider

With an OpenID Connect provider as the company sign-in, Iglu looks in the directory that it
[sends by SCIM](scim.md), by user name and email address, and only for addresses in
`identity.allowed_email_domains`. Set that list: without it Iglu looks up nobody.

- **Found in directory**: the invitation is tied to that person's record, and only the account of
  that record claims it.
- **Not found yet**: Iglu looks again daily. Meanwhile a sign-in with that provider claims it if its
  record has that address, or if the provider marks the address as verified (`email_verified`), in one
  of those domains.

Without SCIM every invitation stays **Not found yet** and is claimed by the verified address.
Invitations from before a change of the company sign-in are looked up again at the new one.

### Contractors

GitHub-only people (contractors) are matched on the GitHub login you enter, together
with the usual organisation membership check. Matching on a GitHub account's verified
email is off by default (`identity.match_github_by_email`). Turning it on lets anyone
who can add a verified address in the firm's domains to a GitHub account in the firm's
organisation claim an email-only invitation for that address, so keep it off unless
GitHub accounts are managed by the firm.

## The first sign-in

The first sign-in creates the user, gives them the invitation's groups (each ending at
the earlier of its own end and the invitation's) and roles, and marks it claimed, all at
once. The audit log records `pending_user.claim` with how they were matched. Someone who
signs in before their start date sees "Your Iglu access starts on …" with the welcome
note, and gets their access on that day (`pending_user.start`). Until then
they have `Everyone` only, but the Learn page, the welcome and the first-day path already
follow the invited groups. With **Practice before access starts**
(`learning.practice_before_start`) on, they can also start a practice igloo, with those
groups' apps and the usual practice limits.

Invited people show in their groups' member lists as **Not signed in yet**.

## Expiry and access reviews

An invitation nobody signs in to is flagged **Not signed in after 60 days**, and expires
after `identity.pending_expiry_days` (90 by default) as `pending_user.expire`. Access
reviews of a group list its open invitations as "Invited but never signed in": removing
one takes that group off the invitation. A review over everything
also lists each open invitation that pre-assigns roles, for admins to decide; removing it
takes the roles off the invitation.

When an invitation's end date passes, its groups lapse with it. If nothing else gives
the person access (no other group, linked group, role or temporary grant), Iglu
suspends them once (`pending_user.lapse`). An admin can lift it like any suspension.

## The first day

A group's **First day** settings set its members' persona (when the invitation sets
none), a welcome message, tutorials pinned for them, and whether the guided tour is
required. **Preview first day** on an invitation, or **First day** beside a person in
Admin → Users, shows exactly what they see: persona, welcome screen, the tutorial path
(each step included or skipped with the reason, and when required training is due) and
what they may use.
