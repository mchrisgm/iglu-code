# When someone leaves

Iglu notices a leaver by itself. You remove the person where you always do, in Entra, in the
firm's OpenID Connect provider or in your GitHub organisation, and Iglu follows within about 15
minutes. If that provider [sends its people by SCIM](scim.md), it takes seconds.

## What Iglu does

Every 15 minutes Iglu asks each account's provider, with the refresh token from the
person's last sign-in, whether it still vouches for the account.

| What changed at the provider | What Iglu does |
|---|---|
| The account at the [company sign-in](roles.md#who-a-role-reaches) is disabled or deleted, or its sign-in sessions are revoked (the provider answers `invalid_grant`) | Disables that account in Iglu, **suspends the user** and ends all their sessions, even if they also have another account. |
| The same at Microsoft or the OpenID Connect provider while it is not the company sign-in | Disables that account and ends the sessions that signed in with it. If the person has no other valid account with a button on the sign-in page, they are suspended. |
| The person is no longer an active member of any organisation in `identity.github_orgs`, or withdrew the GitHub App's access | Disables the GitHub account in Iglu and ends the sessions that signed in with it. If it was their only valid account, the user is suspended. |
| With [SCIM](scim.md#when-somebody-leaves): the provider says that the person is not active, or deletes them | At once the same as if their account there were refused. It does not wait for the 15 minutes. |
| The provider cannot be reached, or answers with an error | Nothing. Iglu tries again 15 minutes later. An outage never suspends anyone. |

A suspended user has no sessions and cannot sign in. Each change is in Iglu's log as
`account disabled: its provider no longer vouches for it`, with the provider, the
login, the user ID and whether the user was suspended.

## Coming back

The provider decides. Somebody whom SCIM suspended comes back when the provider has them as
active again. In every other case, when a person can sign in there again (the
account was re-enabled, they rejoined the organisation, or they only had their
password reset), their next sign-in to Iglu turns the account back on and lifts the
suspension. Nobody has to do anything in Iglu.

Three exceptions:

- A user whose company account is still refused stays suspended, even if they sign
  in with another one. The company sign-in has the last word on whether someone is at the firm.
- A user suspended by a person stays suspended until a person reinstates them
  ([Suspending by hand](#suspending-by-hand)).
- A user whom the SCIM directory has as gone stays suspended, whichever account they sign in
  with. If SCIM is turned off meanwhile, their next sign-in with that provider lifts it.

## Suspending by hand

Someone with `users.suspend` (the `helpdesk` role and those that inherit it) can keep
a person out without waiting for the provider.

Open **Admin → Users**, signed in with your company account. Search for the person by name or
sign-in name, or set **Status** to **Suspended** to see who is suspended and whether
a person, a sign-in provider or the SCIM directory did it.

![The Users list](../screenshots/users-desktop.png)

- **Suspend** ends all the person's sessions and refuses their sign-ins. Iglu asks
  you to confirm.
- **Reinstate** lets them sign in again. If the company sign-in refuses their account at
  that moment, they stay suspended for that reason, and come back by signing in with it. The same
  goes for somebody whom the SCIM directory has as gone, until it has them as active again.
- **Sign out everywhere** ends all their sessions, and the sign-ins of their computers with
  the [iglu command](command-line.md). They can sign in again.

Iglu may ask you to sign in again first: changes like these need a sign-in from the
last few minutes. The list shows 50 people at a time; search to find anyone else.
Someone who has never signed in to Iglu is not listed.

The same through the API: `GET /api/admin/users?q=name&status=suspended`, and
`POST /api/admin/users/{id}/suspend`, `/reinstate` and `/signout`.

- A role limited to some cost centres reaches only people in those cost centres.
- You cannot suspend yourself.
- Suspending one of the last admins is refused: Iglu keeps `admins.min_admins` people
  with the admin role ([Roles](roles.md#the-minimum-number-of-admins)).
- Suspending someone a provider already suspended keeps them out even when the
  provider vouches for them again.
- Someone only a provider or the SCIM directory suspended cannot be reinstated by hand. They
  come back as described above.

Each one is in Iglu's log with who did it; they become audit events with the audit
log.

## Merging two records of one person

When someone signed in once with Microsoft and once with GitHub before linking them,
Iglu has two people for one. Someone with `users.merge` (the `admin` role) for both
people's part of the organisation can merge them.

In **Admin → Users**, find the record to merge away and choose **Merge…**. Search for
the person to keep, pick them and confirm. Everything moves to the person kept: sign-in
accounts, igloos, presets, roles, group memberships and ownerships, user override,
access requests and grants, and notifications. An igloo whose name the person kept
already uses gets `-2` (or the next free number) added, and Iglu says which. The record
merged away is signed out and stays suspended as **Merged into …**. A merge cannot be
undone; the audit log keeps both names.

![Choosing the person to keep](../screenshots/users-merge-desktop.png)

Iglu refuses a merge, with the reason, when:

- both have an account with the same provider (choose **Unlink…** beside one of them
  first; it needs another account to stay, so nobody is locked out);
- both have a user override (remove one first, so nothing is dropped unseen);
- either one was already merged, or is the [break-glass account](break-glass.md);
- you would merge yourself away, or someone into yourself;
- the groups that move would give the person kept a role you could not give by hand, or put them on both sides of an information barrier.

The API: `POST /api/admin/users/{id}/merge` with `{"into": "<id of the person kept>"}`.

## Good to know

- A leaver's projects stay theirs until someone gives them another owner with
  [Change owner](projects.md#changing-the-owner).
- Resetting someone's password or revoking their sessions in Entra also makes
  Microsoft answer `invalid_grant`. Iglu suspends them until they next sign in, which
  takes them a few seconds.
- A person who signed in before this release has no stored token and is not checked
  until they sign in again.
- If a token cannot be read because its encryption key was removed
  ([Encryption keys](encryption-keys.md)), the account is skipped, not disabled. The
  log line `token refresh` counts these as `skipped`.
- With several Iglu servers, each account is checked by one of them at a time.

## What happens to their igloos

A suspended person's igloos are saved and stopped at the next check, within minutes, and
deleted after `identity.suspended_delete_days` (14 by default) unless they are on legal hold. An
igloo with jobs is also kept while another igloo of the same person is on hold. Reinstating the
person before then keeps them. While the SCIM directory has somebody as active, their igloos are not
deleted, whatever else suspended them.

If a colleague needs the work, [transfer the igloo](transfers.md) to them before it is deleted. The leaver
need not be there. The colleague has to accept it. An admin can also
[export the whole igloo](exports.md) and import it for someone later.
