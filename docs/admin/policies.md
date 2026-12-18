# Policies

A policy is a named set of values for the policy fields in the settings registry
(spec §5.1, §5.2): how many igloos a person may have, how big they may be, which
data they may reach. A **grant** policy adds what people may do; a **restrict**
policy caps it. A policy does nothing until it is attached to a group, and then it
reaches that group's members and the members of every group below it.

Policies are managed in Admin → Policies, or through the API described in
`api/openapi.yaml`. The editor shows only the fields a policy sets; **Add a field**
offers the rest by category. Fields marked **Advisory** are best effort, because the
person controls their own igloo (spec §5.6). A policy on a group cannot be deleted;
take it off its groups first.

A group's page lists the policies on it, with **Attach a policy** and **Take off**
for policy admins, and its **Effective settings**: what a member gets through that
group, the groups above it and Everyone, and where each value came from. Someone in
other groups too may get more.

## Per-group values

In Admin → Settings, every setting a policy can set has a folded **Per-group values**
list: each group that sets it through a policy on the group itself, the value, the
policy and its version, and how many active people it reaches (the group's members
and the members of every group below it; everyone, for Everyone).

**Add a value for a group** picks a group and a value. If a policy on the group sets
the setting already, the value goes there; otherwise Iglu creates a small policy
named `<group> · <setting>` holding only that value and attaches it to the group, in
one step. To put the value in a different policy, edit that policy in Admin →
Policies.

## User overrides

A **user override** sets policy fields for one person, with a required reason and an
optional end date. It counts after every policy, restrictions included, so it can
loosen a restriction for that one person; the global ceilings still cap it. A person
has at most one override, and a change replaces it. Once its end date passes it stops
counting at once, and it stays listed until someone removes it.

**Admin → Overrides** lists them. **Give an override** finds the person, takes the
reason, an optional last day, and the fields to set, chosen as in the policy editor.
An override's page shows who changed it last, and has **Edit** and **Remove**.

- `GET /api/admin/overrides` lists them; `GET /api/admin/overrides/{user}` reads one.
- `PUT /api/admin/overrides/{user}` with `{"version": 0, "reason": "…",
  "fields": {"igloos.cores": 16}, "expires_at": "2027-01-31T18:00:00Z"}` creates one;
  later changes name the `version` they read.
- `DELETE /api/admin/overrides/{user}` removes it.

Reading needs `policies.read` and changing needs `policies.propose`, both for the
person's part of the organisation. In P0 a change applies at once; approval by a
second person comes with change requests (spec §13.1).

## Ceilings

An admin can give a policy field a **ceiling** in Admin → Settings: the most any
policy can give for it, whatever group it is attached to. A policy that gives more
is held to the ceiling. The ceiling does not change the global value. Only numbers,
choices from a list, and objects with such parts can have one. Setting, changing or
removing a ceiling is reviewed and saved with the other settings changes, and needs
`settings.manage`.

## What a person ends up with

A person gets the policies on every group they are in (added by hand, or through a
linked Microsoft Entra group or GitHub team), on every group above those, and on
Everyone. Grants are merged by each field's rule, then restrictions cap the result,
then the person's user override sets its fields, then the global ceilings cap
everything and cross-field rules apply (spec §5.3). Where policies only
suggest a value, the nearest group's suggestion wins; Everyone is the farthest.

Anyone signed in can see their own result at `GET /api/entitlements`: each field's
value and the steps that led to it, naming the policy, its version and the group it
came through.

## Who may do what

| What | Needs |
|---|---|
| Read policies | `policies.read` for any part of the organisation. A policy holds the same values wherever it is attached. |
| Create, change or delete a policy | `policies.propose` for the whole organisation, because a policy can be attached anywhere. |
| See which policies a group carries | `policies.read` for that group. |
| Attach a policy to a group, or take it off | `policies.propose` for that group. |
| See a setting's per-group values | `policies.read` for the whole organisation. |
| Add a value for a group | `policies.propose` for the whole organisation. |

The `viewer` role reads policies and `policy_admin` changes them. Every change needs
a sign-in from the last few minutes, like other admin changes. In P0 a change
applies at once; four-eyes approval of policy changes comes with change requests.

## The routes

- `GET /api/admin/policies` lists every policy, built-in ones first.
- `POST /api/admin/policies` creates one: a name (unique whatever the case), a kind
  and the fields it sets, by registry key, such as `{"igloos.cores": 8}`.
- `GET`, `PUT` and `DELETE /api/admin/policies/{policy}`. `PUT` replaces the whole
  policy and names the `version` it read; a field it leaves out is no longer set.
  A policy attached to a group cannot be deleted (409 `attached`).
- `GET /api/admin/groups/{group}/policies` lists the policies on the group itself.
- `POST /api/admin/groups/{group}/policies` with `{"policy": "<id>"}` attaches one;
  `DELETE /api/admin/groups/{group}/policies/{policy}` takes it off.
- `GET /api/admin/settings/{key}/usage` lists a setting's per-group values and the
  people each reaches.
- `POST /api/admin/settings/{key}/group-values` with `{"group": "<id>", "value": 4}`
  makes and attaches `<group> · <setting>`; with `"policy"` and `"version"` it
  changes that policy instead, which must be on the group (404 `not_attached`).

A value is checked against the registry when it is saved. A field a policy cannot
set, or a value outside what the field allows, is refused with 422 `invalid_field`;
a field that does not belong in that kind of policy, such as a suggested default
in a restrict policy, with 422 `wrong_kind`. Both name the field in
`details.field`.

## The built-in policy

`no-access` grants nothing. Iglu creates it and attaches it to `Everyone` the first
time it starts. It cannot be changed or deleted, but you can take it off
`Everyone`, and it stays off. To change what everyone gets, attach another policy to
`Everyone`.
