# Roles and admins

Administering Iglu is built on **permissions**, grouped into **roles**. A role does
nothing until someone holds it. This page covers giving the first roles; the
[permissions reference](../roles-and-permissions.md) lists every permission and what
each built-in role holds.

## Give the first roles with `ROLE_MAP`

Before anyone can manage roles in Iglu, someone has to be an admin. Set `ROLE_MAP` in
the server's environment before the first start. It gives built-in roles to groups of
your sign-in provider, here Microsoft Entra:

```
ROLE_MAP=admin=0f1e2d3c-1111-4222-8333-444455556666,helpdesk=7c2a9b10-1111-4222-8333-444455556666
```

Each entry is `role=group`, separated by commas.

- `role` is a built-in role: `viewer`, `auditor`, `command_auditor`, `helpdesk`,
  `security`, `finance`, `policy_admin`, `approver`, `compliance`, `privacy_officer` or
  `admin`.
- `group` is the **object ID** of an Entra security group, from the group's overview
  page in the Entra admin centre. A group's name does not work. For a group of the
  [OpenID Connect provider](sign-in-oidc.md#a-new-installation-without-entra), write
  `oidc:` and the group exactly as the provider sends it: `admin=oidc:iglu-admins`. A name
  with a comma in it does not fit here; give that role in Iglu.
- A role can go to several groups, and a group can hold several roles: repeat the entry.

Iglu refuses to start if an entry cannot be read, and says which one.

Give `admin` to at least two people, so that nobody is the only person who can fix a
mistake. The `admin` role does not read the audit log or the commands people ran; give
`auditor` or `command_auditor` to the people who should.

### `ROLE_MAP` is read once

Iglu imports `ROLE_MAP` at the first start that has it, and never again. After that,
role assignments live in Iglu. If `ROLE_MAP` later says something different from what
Iglu holds, Iglu keeps what it holds and logs this warning at every start:

```
ROLE_MAP no longer matches the role assignments stored in Iglu.
```

**Roles & admins** shows a banner, "ROLE_MAP is out of date", for as long as that is
so. Iglu compares each time the screen is opened, so the banner also appears when an
admin changes a group's role in the dashboard while `ROLE_MAP` is still set.

![The ROLE_MAP banner](../screenshots/role-map-banner-desktop.png)

To stop the warning and the banner, remove `ROLE_MAP` from the environment and
restart. `GET /api/admin/role-map` gives the same answer as `{"differs": true}`.

## The emergency admin list

`IGLU_BOOTSTRAP_ADMIN_UPNS` is for first setup when you cannot use your provider's groups yet,
and for getting back in when nobody holds `admin` any more:

```
IGLU_BOOTSTRAP_ADMIN_UPNS=adm-lucy@firm.example,carol@firm.example
```

Each entry is the Microsoft sign-in name (user principal name) of an account, in upper or
lower case, or `oidc:` and the **Subject ID** of an account at the OpenID Connect provider,
letter for letter. People find theirs on their **Profile**. While the variable is set, a person
signed in with that account holds the `admin` role for the whole organisation, whatever roles
are stored. Like every role it counts only in a session of the
[company sign-in](#who-a-role-reaches), and not for a suspended person or a disabled account.

The list bypasses everything Iglu does to keep role changes safe, so treat it as a
break-glass tool:

- Iglu logs a warning when it starts with the list set, and a warning naming the user
  every time the list gives someone their permissions.
- Assign the roles you need in Iglu, then remove the variable and restart.
- Anyone who can change the server's environment can make themselves an admin with it.
  Protect the environment accordingly.

## Who a role reaches

A role given to an Entra group reaches the people in it, nested groups included. One given
to a group of the OpenID Connect provider reaches the people for whom the provider sends that
group. Iglu reads each person's groups when they sign in and every 15 minutes
([Sign in with Microsoft](sign-in-microsoft.md)), so adding someone to the group, or
removing them, takes effect within 15 minutes or at their next sign-in.

A role given to an Iglu group reaches its members and the members of the groups
nested under it, at once. A member counts when they were added by hand and the
membership has not ended, or when the group is linked to a group of the company sign-in
that they hold.
Membership through a linked GitHub team never gives a role. A role cannot be given
to `Everyone`, and a group cannot be deleted while it holds a role.

Adding people to a group that holds a role, or to a group below one, gives them
that role. So it needs what giving the role needs: `roles.assign` and every
permission the role gives. That goes for adding members, applying an import,
linking a provider's group and nesting one group under another, and nobody can put
themselves in a group that way. A group's owners and `groups.members.manage`
staff groups that hold no role as before.

Roles count only in a session that signed in with the **company sign-in**: Microsoft, or the
[OpenID Connect provider](sign-in-oidc.md#make-it-the-company-sign-in) once an admin has made
it that (`identity.company_provider`). A person who signs in with GitHub holds no role in that
session, even if their company account has one. GitHub teams never give a role.

Only groups of the company sign-in give roles. A role given to a group of the other
provider stays stored, marked **Not in use**. The rest of this page says company account for an
account at whichever provider that is.

A person can see what their session holds: `GET /api/me` lists it under `permissions`.

## Separate admin accounts

Many firms give admins a second, privileged account (`adm-lucy@firm.com`) and keep the
everyday one for ordinary work. The **admin account rule** makes Iglu hold to that.
Set `admins.admin_upn_pattern` to a regular expression, or seed it at the first start:

```
ADMIN_UPN_PATTERN=^adm-.*@firm\.com$
```

Roles then count only for a company account whose sign-in name matches the rule.
Letter case is ignored. Roles assigned to any other account stay where they are but
are inactive, and a check for that account answers:

```
Denied: the roles assigned to this account are inactive: account does not match the admin account rule (ADMIN_UPN_PATTERN).
```

Every Iglu permission is an admin permission, so the rule covers every role,
`auditor` and `helpdesk` included. Check that the rule matches your own admin account
before you set it. If it matches nobody, use the emergency admin list above to get
back in: the list works whatever the rule says. An empty rule, the default, lets
roles count for every account.

## Roles through Entra PIM groups

Give roles to Entra groups whose membership is managed with Privileged Identity
Management, and a person holds the role in Iglu only while they have activated the
group in Entra. Iglu reads each person's groups when they sign in and every 15
minutes after that, so both the activation and its end are picked up.

Someone who has just activated a group does not have to wait: **Profile → I just
activated a role** asks Microsoft at once. The button is shown in sessions signed in
with Microsoft. If Iglu answers that it cannot ask again for the account, signing
out and in does the same.

![The Profile page after checking groups](../screenshots/profile-groups-desktop.png)

## Admin sessions

A session that holds any role is an admin session, and Iglu holds it to stricter
limits than an ordinary one:

- it ends 4 hours after sign-in, however active it is. Change this with
  `admins.admin_session_hours` (1 to 24), or seed it with `ADMIN_SESSION_HOURS`;
- it ends after 15 minutes without use. A page that is only open is no use of it: what
  counts is what the person does in Iglu, an editor, a desktop or a hosted site.

Where the general session lifetime or idle timeout is shorter, the shorter one
applies. The limits follow the roles: a session becomes an admin session as soon as
its person is given a role, and its 4 hours count from when they signed in.

While a session holds a role, every page shows an **Admin mode** bar under the top
bar. A session signed in with GitHub never holds a role, so it is never an admin
session.

## Changes need a recent sign-in

Reading is open for the whole admin session. Changing something is not: Iglu makes
the change only if the person signed in with their company account within the last 10
minutes. After that it answers `step_up_required`, and the person signs in again (the provider
asks for their credentials, whatever session it still has) and repeats the change.
Set the window with `identity.step_up_window`, from 1 minute to 1 hour.

Iglu reads the time of the sign-in from the `auth_time` claim. If the Entra app
registration or the OpenID Connect provider does not send it, no admin change goes through.
See [Sign in with Microsoft](sign-in-microsoft.md) and
[Sign in with OpenID Connect](sign-in-oidc.md#what-the-test-tells-you).

## Custom roles

`POST /api/admin/roles` creates a role of your own from permissions in the
[permissions reference](../roles-and-permissions.md) and the roles it inherits from.
It needs `roles.manage`. Iglu refuses a role whose name is taken, one that would
make a cycle or a chain of more than 6 roles, and one that gives anything its
creator does not hold for the whole organisation. A role's name is 2 to 63
lower-case letters, digits and underscores.

`PATCH /api/admin/roles/{id}` changes a custom role. Send the `version` you read and
only the fields to replace: `name`, `description`, `permissions`, `parents`. If
someone else changed the role in the meantime Iglu answers `stale`; read it again and
repeat the change. The same rules apply as for a new role, so you can change a role
only if you hold everything it gives.

`DELETE /api/admin/roles/{id}` deletes one. Iglu refuses with `in_use` while another
role inherits from it or anyone is assigned it. Built-in roles cannot be changed or
deleted; make a custom role that inherits from one.

### What a change would do

`GET /api/admin/roles/{id}/impact?permissions=…&parents=…` answers before you save:
how many people hold the role now, and which permissions it would start and stop
giving. Repeat `permissions` and `parents` once per value, as they would be saved.
It changes nothing and needs `roles.manage`.

## Giving roles

`GET /api/admin/role-assignments` lists every assignment with its status: `active`,
`expired`, `not_in_use` for a group of a provider that is not the company sign-in, or
`inactive` for an account that does not match the
[admin account rule](#separate-admin-accounts).

`POST /api/admin/role-assignments` gives a role. It needs `roles.assign` and a recent
sign-in. Name the role, the person (`user`, by id), Iglu group (`iglu_group`, by id) or
provider's group (`entra_group` by object ID, `oidc_group` as the provider sends it), and
the scope: `{"type":"global"}`,
`{"type":"cost_centres","values":["CC-100"]}` or
`{"type":"groups","group_ids":["…"],"include_descendants":true}`. `expires_at` and
`reason` are optional.

A scope of groups covers the groups named and the people in them directly: added by
hand, or holding a linked group of a sign-in provider. With `include_descendants` it
also covers every group below them and their people. The Users and Groups lists show
someone with such a role only what it covers. `Everyone` cannot be a scope; use the
whole organisation instead.

Iglu refuses when:

- you would give a role to yourself, or to a group you are in (for an Iglu group,
  also a group above yours);
- the role gives something you do not hold for that scope or wider (a role you
  hold for a group alone does not reach the groups below it); An admin does
  not hold the audit, barrier and privacy permissions, so `auditor`,
  `command_auditor`, `compliance` and `privacy_officer` cannot be given by an admin.
  Give the first of each with `ROLE_MAP`; after that, someone who holds the role and
  `roles.assign` can pass it on;
- the role is `admin` and the scope is not the whole organisation;
- the person's account does not match the admin account rule.

Add `"eligible": true` for a [just-in-time role](#just-in-time-roles), and
optionally `max_activation_hours`.

`DELETE /api/admin/role-assignments/{id}` takes a role away. You cannot remove your
own assignment, or one of a group you belong to; ask another admin.

`GET /api/admin/role-assignments/people?q=jane` finds the `principal_id` of a person
by part of their name or sign-in name. It needs `roles.assign`.

### The minimum number of admins

Iglu keeps at least 2 people with the `admin` role and answers `min_admins` to a
removal that would leave fewer. Change the number with `admins.min_admins` (1 to 20),
or seed it with `MIN_ADMINS`. Only people who can use the role count: not suspended
people, accounts outside the admin account rule, or roles that are scoped, expired
or eligible (just-in-time). People on the emergency admin list do not count, and
neither do members of a provider's group who have never signed in to Iglu.

The same rule holds where a group carries the role: changing or deleting the group,
taking a person or a provider's group out of it, and a removal decided in an access
review are all refused when they would leave fewer admins.

While fewer people than that hold it (and never fewer than two, whatever
`admins.min_admins` says), every page of the admin area shows a red warning to anyone
with `roles.read`, with a link to give the role to someone else for those who can
(spec §4.1). `GET /api/admin/warnings` returns the same.

![The warning on an admin page](../screenshots/admin-warning-desktop.png)

## Just-in-time roles

An **eligible** assignment gives a role that is off until its holder activates it,
for a few hours and with a reason. Use it for access that should not always be on,
such as the `security` role for whoever is on call.

- Give one with `"eligible": true` on `POST /api/admin/role-assignments`.
  `max_activation_hours` says how long one activation can last. It is at most the
  `admins.activation_max_hours` setting (4 hours unless you change it, 1 to 24),
  which is also used when you leave it out.
- The holder sees what they can activate with `GET /api/me/role-activations` and
  activates with `POST /api/me/role-activations`:
  `{"assignment_id":"…","reason":"On call tonight","hours":2}`. This needs a
  [recent sign-in](#changes-need-a-recent-sign-in) with Microsoft. Leave `hours` out
  for the longest time allowed.
- The role counts at once and stops by itself: after the hours asked for, when the
  assignment's own end date arrives, or when the assignment is removed. A role that
  is active cannot be activated again until it has ended.
- Every activation is in the audit log, and everyone holding the `admin` role is
  notified of it (see [Notifications](notifications.md)).
- For an assignment to a provider's group, each member activates for themselves.
- Lowering `admins.activation_max_hours` shortens what existing eligible roles
  allow. An activation that is already running keeps its end time.

Eligible roles do not count towards [the minimum number of admins](#the-minimum-number-of-admins),
even while active, and the role editor's impact preview leaves their holders out.

Each activation is written to the server log with the role, the person and the end
time. The audit log and a notice to admins follow with those features.

If your roles come through Entra groups, Entra PIM does the same job on the
Microsoft side; see [Roles through Entra PIM groups](#roles-through-entra-pim-groups).

### In Iglu

When you [give a role](#giving-and-removing-roles-in-iglu), tick **Only when
activated**. You can set the longest activation in hours, or leave it empty for the
longest time Admin Settings allow. The assignments list marks the role **Only when
activated**.

![Giving a just-in-time role](../screenshots/give-eligible-role-desktop.png)

The person finds it on their **Profile** under **Roles you can activate**, in a
session signed in with their company account. **Activate** asks for a reason and for how long.
If their sign-in is more than a few minutes old, Iglu asks them to sign in again
first and keeps what they typed.

![Activating a role](../screenshots/activate-role-desktop.png)

The page then shows the role as **Active** with the time it ends, and what the role
allows is available at once.

![An active role on Profile](../screenshots/profile-role-active-desktop.png)

In mock mode (`make demo`), Maya Moore is on call and can activate the `security`
role.

## Reading roles in Iglu

Anyone who holds a role sees **Admin** in the top bar. It opens **Roles & admins**,
the list of roles with what each inherits from and how many permissions it gives.
A role's page lists every permission it gives by category, marked **Own** or
**Inherited from** the role it comes from.

![The roles list](../screenshots/roles-desktop.png)

## Seeing what you can do

Your own **Profile** has **What you can do**: every admin permission you hold, by
category. Open a category to see each permission with the role it comes from, the
role it is inherited from if any, whether the role was given to you or to an Entra
group you are in, and whether it covers the whole organisation or only some cost
centres. A permission you hold in two ways shows both.

![What you can do, on Profile](../screenshots/profile-permissions-desktop.png)

The section is there only if you hold something. A just-in-time role appears in it
while it is active. If you have been given roles but signed in with an account that
does not match the [admin account rule](#separate-admin-accounts), the section says
so instead. Scripts can read the same answer from `GET /api/me/permissions`.

## Making and changing roles in Iglu

With `roles.manage` you also see **New role** on the list, and **Edit** and
**Delete role** on a custom role's page. The editor has the role's name and
description, the roles it inherits from with a graph of the result, and every
permission by category, with the ones it already inherits marked. Before you save it
says how many permissions the role gives and, for an existing role, how many people
the change reaches.

![The role editor](../screenshots/role-editor-desktop.png)

If your sign-in is older than the step-up window, Iglu asks you to sign in again and
brings you back to the editor with your changes, ready to save.

The checklist marks permissions you do not hold yourself; a role that gives one of
them cannot be saved by you.

## Giving and removing roles in Iglu

**Roles & admins** has a second tab, **Assignments**: every role given to a person,
an Iglu group or a provider's group, with its scope, when it ends and the reason. An assignment that ends
within 7 days is marked **Ends in N days**; one that has ended is marked **Expired**,
and one for an account that does not match the admin account rule **Not in effect**.
Iglu also sends a notification 7 days and 1 day before an assignment ends: to the
person who holds it (for an assignment to a person) and to whoever gave it (see
[Notifications](notifications.md)).

![The assignments list](../screenshots/assignments-desktop.png)

With `roles.assign` you also see **Give a role** and a **Remove** button on each row.
To give a role:

1. Choose the role. If it gives something you do not hold, Iglu says so here.
2. Search for the person by name or sign-in name and choose them. Only people who
   have signed in with their company account are found. For an Iglu group, choose **An Iglu
   group** and pick it from the list. For an Entra group, choose **An Entra group**
   and paste its Object ID from Microsoft Entra. For a group of the OpenID Connect
   provider, choose **An OpenID Connect group** and write it exactly as the provider
   sends it.
3. Under **Where it counts**, leave **The whole organisation**, or choose **Some
   groups** and tick them (and **Include the groups below** if those count too), or
   **Some cost centres** and list them. Iglu names the permissions that then do not
   count.
4. Optionally tick **Only when activated** for a [just-in-time role](#just-in-time-roles).
5. Optionally set an end date (the role stops at the end of that day) and a reason.

![Giving a role](../screenshots/give-role-desktop.png)

![Giving a role to an Iglu group for some groups](../screenshots/give-role-group-desktop.png)

The list and the admin directory name groups when you can read them (`groups.read`);
otherwise they count them.

Removing asks you to confirm and takes effect at once. The rules under
[Giving roles](#giving-roles) apply here too, and Iglu shows the reason when it
refuses.

## The admin directory

The third tab, **Admins**, answers "who can administer Iglu?". It lists everyone who
holds a role and has signed in with their company account. For each person it shows:

- the accounts they can sign in with;
- how many admin sessions they have open (sessions of the company sign-in, the only
  ones roles count in) and when one was last used;
- when they last did something as an admin: the newest successful entry in the audit log,
  made while they held a role, that changed or exported something for others (a setting,
  a policy, a role, a suspension, a quarantine, an export and the like). Signing in,
  switching a role on and work on their own igloos and projects do not count, nor does
  stopping or deleting an igloo or changing a project, which the log does not tell apart
  from the owner's own;
- each role, the roles it inherits, and how they hold it: given directly, through a
  provider's group, or from the [emergency admin list](#the-emergency-admin-list);
- where the role applies and when it ends;
- **Only when activated** or **Active until** for a
  [just-in-time role](#just-in-time-roles), and **Not in effect** for an account the
  [admin account rule](#separate-admin-accounts) switches off.

![The admin directory](../screenshots/admins-desktop.png)

A member of a provider's group who has never signed in to Iglu is not listed: Iglu learns
who is in a group when they sign in.

With `users.suspend` you see **Sign out everywhere** beside each person but yourself.
It ends every session of theirs at once, on every device, whatever they signed in
with. It takes nothing else away: they keep their roles and can sign in again. To
stop that, remove their roles on the Assignments tab, or suspend them
([Offboarding](offboarding.md#suspending-by-hand)).

## Check access

The fourth tab, **Check access**, answers "can this person do this, and why?". It
needs `roles.read`.

1. Search for the person and choose them.
2. Choose the permission.
3. Optionally choose who the action would be done to. Leave it empty to ask about the
   whole organisation.
4. Press **Check access**.

![Check access](../screenshots/check-access-desktop.png)

The answer names the role, how the person holds it and where it applies:

> Allowed: users.suspend via role "helpdesk", assigned to Entra group …, scope global.

or says what is missing:

> Denied: users.suspend is held only for cost centres CC-100, and this is outside them.

It is the answer for a session of theirs signed in with their company account right now: a
just-in-time role counts only while it is active, and a person with no company
account is always denied. A role limited to some cost centres allows an action only
on a person in one of them, so name that person in step 3 to check it.
