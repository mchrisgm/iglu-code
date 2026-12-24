# People and groups by SCIM

The firm's identity provider can send Iglu its people and groups as they change. Okta,
PingOne, JumpCloud, OneLogin and authentik do this under the name *provisioning* or
*SCIM*. It works beside [sign-in with OpenID Connect](sign-in-oidc.md) with the same
provider, and it is not needed for it.

| | With SCIM | Without it |
|---|---|---|
| Groups | As soon as they change | At each sign-in, and every 15 minutes |
| A group gets another name | It keeps its roles and links | It is another group, unless the provider sends IDs |
| Department, title, cost centre | As soon as they change | From claims, where the provider has them |

A record that arrives is not an account. People get one at their first sign-in, as always.

## What the provider needs to reach

The provider calls Iglu, at `https://<your Iglu address>/scim/v2`. Iglu usually stands on
a private network, so choose one of these:

- **The provider runs on the same network**, such as authentik on your own host.
- **The provider has an agent for your network**, as Okta does. The agent calls Iglu, and
  nothing is opened to the internet.
- **A reverse proxy publishes `/scim/v2`, and only that path**, and lets in only the
  provider's published addresses. Give the token the same addresses (see below), so that
  Iglu checks them as well. For that, Iglu has to know the proxy: see `TRUSTED_PROXY_CIDRS`.

If none of them is possible, leave SCIM off. Everything else goes on as before.

## Set it up

1. In **Admin → Settings → Identity & sessions**, save the issuer of the
   [OpenID Connect provider](sign-in-oidc.md#3-set-up-iglu). The directory belongs to it.
2. Choose **Match people by** (`identity.scim_match`):

   | Value | When |
   |---|---|
   | `external_id` | The record's `externalId` is the `sub` of the sign-in. Okta and authentik do this |
   | `user_name` | The provider sends no such ID, as JumpCloud, or another one. The record's `userName` must then be the [sign-in name](sign-in-oidc.md), from a field that people cannot edit themselves: whoever could take another person's name would get that person's groups. People are matched when they next sign in |

3. Turn on **Take people and groups by SCIM** (`identity.scim_enabled`).
4. Under **SCIM directory**, choose **Make a token**. Say where it is used, how long it is
   good for (365 days at most) and, if you can, which addresses it may come from. Copy it:
   it is shown once. Your browser makes it up and sends Iglu only a hash, so nobody can
   read it later, not even whoever approves the change. Where change approval is on, the
   token works once a second person has approved it.
5. At the provider, enter the address and the token (as a bearer token, in the
   `Authorization` header), have it test the connection, and assign the people and
   groups that use Iglu.
6. Run **Test sign-in**. It shows whether your own record was found, and the groups in it.

![The SCIM directory in Settings](../screenshots/scim-directory-desktop.png)

### At the provider

| Choice | Value |
|---|---|
| Version | SCIM 2.0 |
| Unique field of a person | `userName`, the same name that people sign in with |
| Send | New people, changed people, people who leave, groups and their members |
| Passwords | Off. Iglu drops them unread |
| Import from Iglu | Off. Iglu takes people from the provider, not the other way |

## Take groups from SCIM

Until you say so, groups still come from the sign-in. To move over:

1. Send the groups, and look under **What it sent** to see that they arrived.
2. Give the roles again: **Give a role** to **An OpenID Connect group**, and choose the
   group in the list. In the same way, [link](groups.md#making-and-changing-a-group) the
   groups that Iglu groups are linked to. Until the change they are marked **Not in use**.
3. Set **Groups come from** (`identity.oidc_groups_source`) to `scim`.

While this provider is the company sign-in, Iglu tries the change first. It refuses it if fewer
than `MIN_ADMINS` people would hold the admin role afterwards, or if you could not change
settings any more yourself. The change reaches everybody within a minute. SCIM cannot be
turned off while groups come from it. Roles and links that name a group of the token are kept,
not in use, for the way back.

A group chosen from the list is stored by its record. The provider can rename it and nothing
changes; if it deletes it and makes a new one of the same name, that one has no roles.

## How a record finds its account

The first match holds for good, so a new person who gets the user name of somebody who left
does not get their account. An account whose record the provider deleted takes the new record
at the next sign-in.

Department, job title, cost centre and kind of worker come from the record from then on. A
field that the provider does not send stays as the claims say.

## What Iglu keeps

User name, external ID, names, the work email address, job title, kind of worker, department,
cost centre, manager, and whether the person is active. Everything else that arrives is
dropped, passwords too. When the provider deletes somebody, Iglu keeps the record without its
groups for 30 days (`identity.scim_deleted_record_days`), so that a mistake can be undone.
[Privacy](privacy.md) covers the export and the erasure of a record. If the provider still has
a person you erased, it sends them again: take them out there first.

## When something is wrong

**SCIM directory** in Settings shows when the last request came, how many people and groups
Iglu has, and the last ten things it refused. Whoever manages settings gets a notice:

- when nothing has arrived for 72 hours (`identity.scim_silent_hours`). Nobody loses access
  for it;
- 30 days before a token ends.

To replace a token, make the second one, enter it at the provider, and revoke the first.
Two can be good at the same time.

| What you see | What to do |
|---|---|
| The provider gets `401` | The token is wrong, revoked or over, or it came from another address. The server's log has the reason, as `scim.refused` |
| The provider gets `404` for everything | SCIM is off, or no issuer is set |
| `A group cannot be a member of a group here` | Have the provider send the people inside as direct members |
| `A member is not a person Iglu was sent` | Assign the people of the group to the application too |
| `Another person here has that userName or externalId` | Two people at the provider have the same one. If one of them left, delete that person there |
| The provider gets `429` | More than 1,200 requests came in a minute from one address. Providers wait and send again |
| **SCIM record: Not found** in Test sign-in | **Match people by** does not fit the provider, or you are not assigned to the application |

Each change is in the audit log as `scim.person.…` or `scim.group.…`, with the token that made
it, and `iglu_external_request_duration_seconds{system="scim"}` counts what the
provider sends ([Metrics](metrics.md)).

## Another provider

Setting the issuer of another provider empties the directory and ends its tokens, because the
new provider uses its own IDs. Iglu asks before it does that.

## What Iglu answers

`/scim/v2/ServiceProviderConfig`, `/ResourceTypes` and `/Schemas` describe it, and need the
token too. `/Users` and `/Groups` take GET, POST, PUT, PATCH and DELETE. A list has at most
200 records and can be filtered by one attribute with `eq`: `userName`, `externalId` or
`emails.value` for people, `displayName` or `externalId` for groups. There is no bulk
endpoint, no sorting and no `ETag`.

Iglu was built to the published SCIM documents of Okta and JumpCloud and to RFC 7643 and
7644. It has not been tried with a real tenant of either.

## Trying it

In `make demo`, turn the setting on, make a token, and choose **Open the simulated provider**
(`/mock/scim`). It sends the demo firm's people and groups with your token. Then somebody can
join, move to another team, or a group can get another name.
