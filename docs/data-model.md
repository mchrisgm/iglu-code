# Data model

Every table Iglu creates, with its columns, indexes and foreign keys (spec §27). The
schema is defined by the migrations in [`migrations/`](../migrations), which are
embedded in the server and applied on startup.

The first part explains the tables whose columns need words. The second,
[Every table](#every-table), is read from the database itself and a test keeps it
complete.

Conventions: times are `timestamptz` in UTC; JSON is `jsonb`; identifiers are `uuid`.

## Settings and configuration

### `settings`

Setting values only. Definitions (type, default, validator, category) live in the code
registry, not in the database. Created by migration `00001`.

| Column | Type | Null | Notes |
|---|---|---|---|
| `key` | `text` | no | Primary key. The registry key, for example `system.auto_migrate`. |
| `value_json` | `jsonb` | no | The value, validated against the registry definition. |
| `updated_by` | `uuid` | yes | The user who last changed it. Foreign key to `users`, set to null if the user is deleted (migration `00002`). |
| `updated_at` | `timestamptz` | no | Defaults to `now()`. |
| `change_request_id` | `uuid` | yes | The change request that applied it. Becomes a foreign key to `change_requests`. |

Indexes: the primary key on `key`.

### `setting_ceilings`

Global ceilings: a cap on what any policy gives, for the numbers, enums and objects
of them that policies set (§5.3 step 5). Kept apart from `settings`, whose value is
only what people get when no policy sets the field (D-092, D-094). Created by
migration `00018`.

| Column | Type | Null | Notes |
|---|---|---|---|
| `key` | `text` | no | Primary key. The registry key, for example `igloos.cores`. |
| `value_json` | `jsonb` | no | The ceiling, validated against the registry definition. |
| `updated_by` | `uuid` | yes | Foreign key to `users`, set to null if the user is deleted. |
| `updated_at` | `timestamptz` | no | Defaults to `now()`. |
| `change_request_id` | `uuid` | yes | Becomes a foreign key to `change_requests`. |

## Identity

Created by migration `00002` (spec §4).

### `users`

One row per person. Created on their first sign-in.

| Column | Type | Null | Notes |
|---|---|---|---|
| `id` | `uuid` | no | Primary key, generated. |
| `display_name` | `text` | no | From the provider, refreshed on each sign-in. |
| `email` | `text` | yes | From the provider. Never used to match accounts. |
| `status` | `text` | no | `active` or `suspended`. |
| `suspended_reason` | `text` | yes | Set exactly when `status` is `suspended` (a check constraint): `provider` when a sign-in provider stopped vouching for the person, which their next verified sign-in lifts, `manual` when a person suspended them, or `merged` when they were merged into someone else (migration `00037`). |
| `merged_into` | `uuid` | yes | For someone merged: the person they were merged into, who now holds everything of theirs. References `users`, set to null if that person is deleted. |
| `suspended_at` | `timestamptz` | yes | When the person was suspended; cleared on reinstatement. Their igloos are deleted `identity.suspended_delete_days` after it (§4). Empty for a suspension older than this column: nothing is deleted on it. |
| `created_at` | `timestamptz` | no | Defaults to `now()`. |
| `last_login_at` | `timestamptz` | yes | |
| `department` | `text` | yes | From Microsoft Graph, written at every Microsoft sign-in and token refresh (migration `00007`). Null when the directory says nothing or the person has no Microsoft account. |
| `job_title` | `text` | yes | As `department`. |
| `cost_centre` | `text` | yes | Graph's `employeeOrgData.costCenter`. As `department`. |
| `manager_user_id` | `uuid` | yes | The user who holds the Microsoft account Graph names as the person's manager. Null while that person has never signed in. Foreign key to `users`, set to null if the manager is deleted; never the user themselves (a check constraint). |

### `identities`

The provider accounts a user signs in with. One user can have one of each provider.

| Column | Type | Null | Notes |
|---|---|---|---|
| `provider` | `text` | no | `microsoft`, `github` or `oidc`. |
| `subject` | `text` | no | The provider's permanent id: the Entra object id, the numeric GitHub user id, or for `oidc` the issuer and its `sub` with a space between them. |
| `issuer` | `text` | no | The issuer of an `oidc` account, read back from `subject` by the database (migration `00923`); empty for the others. |
| `user_id` | `uuid` | no | Foreign key to `users`, deleted with the user. |
| `login` | `text` | no | The current sign-in name, refreshed on each sign-in. For display only. |
| `status` | `text` | no | `active`, or `disabled` once its provider no longer vouches for it. A verified sign-in with the account makes it `active` again. |
| `linked_at` | `timestamptz` | no | Defaults to `now()`. |
| `token_checked_at` | `timestamptz` | yes | When the provider was last asked about the account (a sign-in counts). The refresh task takes accounts not asked for 15 minutes. |
| `refresh_token` | `bytea` | yes | The provider's refresh token, encrypted with the keyring (AES-256-GCM, key ID first) and bound to this row's `provider` and `subject`. Replaced at each sign-in that brings one. Never returned by the API. |
| `access_token` | `bytea` | yes | GitHub only: the access token of the last refresh, sealed and bound as the refresh token is. Every server uses this one, because GitHub ends it when any server refreshes. Emptied at a sign-in, when the account is disabled and by `iglu-admin rotate-keys`; the next use refreshes. |
| `access_expires_at` | `timestamptz` | yes | When that access token expires, 8 hours after the refresh. |
| `token_client` | `text` | no | The client ID the refresh token was given to (migration `00927`). The provider refuses it to another one, so the account is not asked about with it. Empty when it is not known. |

Primary key `(provider, subject)`, so an account belongs to one user only. Unique index
on `(user_id, provider)`, so a user has at most one account of each provider. Index on
`user_id`.

### `sign_in_tests`

Created by migration `00923`. The last test sign-in at the OpenID Connect provider,
one row at most. The button on the sign-in page can be switched on only while the
last test passed with the settings in force.

| Column | Type | Null | Notes |
|---|---|---|---|
| `provider` | `text` | no | Primary key; always `oidc`. |
| `settings_hash` | `text` | no | SHA-256 of the provider's settings that the test ran with. |
| `passed` | `boolean` | no | |
| `report_json` | `jsonb` | no | What the provider sent: subject, sign-in name, verified e-mail, groups, and whether a refresh token and `auth_time` arrived. Never a token. |
| `tested_by` | `uuid` | no | Foreign key to `users`, deleted with the user. |
| `tested_at` | `timestamptz` | no | |

### `external_groups`

Created by migration `00006`. The groups each account holds at its provider: Entra
security groups (nested ones included) and GitHub teams in the allowed organisations.
An account's rows are replaced whole at each sign-in and each token refresh, and
deleted when the account is disabled or unlinked.

| Column | Type | Null | Notes |
|---|---|---|---|
| `provider` | `text` | no | With `subject`, a foreign key to `identities`, deleted with the account. |
| `subject` | `text` | no | |
| `group_id` | `text` | no | The provider's permanent id: the Entra group's object id or the numeric GitHub team id. |
| `name` | `text` | no | For display: `organisation/team-slug` for GitHub. Empty for Microsoft, which gives ids only. |

Indexes: the primary key on `(provider, subject, group_id)`; `(provider, group_id)`
for "who holds this group?".

### `sessions`

Server-side sessions. The cookie holds a random token; this table holds only its
SHA-256, so a copy of the table cannot be used to sign in.

| Column | Type | Null | Notes |
|---|---|---|---|
| `id_hash` | `bytea` | no | Primary key. SHA-256 of the cookie token. |
| `user_id` | `uuid` | no | Foreign key to `users`, deleted with the user. |
| `auth_provider` | `text` | no | The provider this session signed in with: `microsoft`, `github`, `oidc` or `breakglass`. |
| `ip` | `inet` | yes | The client address at sign-in. |
| `user_agent` | `text` | no | The browser at sign-in. |
| `created_at` | `timestamptz` | no | When the person signed in. |
| `last_seen_at` | `timestamptz` | no | Updated at most once a minute while the session is used. |
| `expires_at` | `timestamptz` | no | The absolute end, fixed at sign-in. A shorter lifetime that holds later (an admin session, a lowered setting) ends the session sooner. |
| `authenticated_at` | `timestamptz` | yes | When the person last entered their credentials at the provider (migration `00011`); step-up compares against it. Null when the provider did not say. |

Indexes on `user_id` and `expires_at`.

## Roles

Created by migration `00008` (spec §4.1). Permissions are a catalogue in code
([permissions reference](roles-and-permissions.md)), not a table.

### `roles`

One row per role. The built-in roles are written from code each time the server starts:
a built-in role changed here is put back.

| Column | Type | Null | Notes |
|---|---|---|---|
| `id` | `uuid` | no | Primary key, generated. |
| `name` | `text` | no | Unique. A custom role cannot have a built-in role's name. |
| `description` | `text` | no | Defaults to empty. |
| `permissions_json` | `jsonb` | no | The role's own permissions: an array of catalogue names (a check constraint requires an array). Inherited permissions are not repeated here. |
| `is_builtin` | `boolean` | no | Built-in roles ship with Iglu and cannot be changed or deleted. |
| `version` | `integer` | no | Starts at 1 and goes up by one with every change. |

### `role_parents`

One row per "this role inherits from that role". A role may have several parents.

| Column | Type | Null | Notes |
|---|---|---|---|
| `role_id` | `uuid` | no | The role that inherits. Foreign key to `roles`, deleted with it. |
| `parent_role_id` | `uuid` | no | The role inherited from. Foreign key to `roles`; a role that others inherit from cannot be deleted. |

Primary key `(role_id, parent_role_id)`. A role is never its own parent (a check
constraint); longer cycles and chains deeper than 6 are refused by the server before
it saves. Index on `parent_role_id`.

### `role_assignments`

One row per "this principal holds this role" (migration `00009`).

| Column | Type | Null | Notes |
|---|---|---|---|
| `id` | `uuid` | no | Primary key, generated. |
| `role_id` | `uuid` | no | Foreign key to `roles`; a role that is assigned cannot be deleted. |
| `principal_type` | `text` | no | `user`, `iglu_group`, `entra_group` or `oidc_group`. |
| `principal_id` | `text` | no | The user id, the Iglu group id, or the Entra group's object id. |
| `scope_json` | `jsonb` | no | `{"type":"global"}` (the default), `{"type":"groups","group_ids":[…],"include_descendants":true}` or `{"type":"cost_centres","values":[…]}`. A scope Iglu does not understand covers nothing. |
| `eligible` | `boolean` | no | An eligible assignment counts only while its holder has activated it. |
| `max_activation_hours` | `integer` | no | Defaults to 4. |
| `expires_at` | `timestamptz` | yes | The assignment stops counting at this moment. |
| `reason` | `text` | no | Defaults to empty. |
| `created_by` | `uuid` | yes | Foreign key to `users`, set to null if that user is deleted. |
| `change_request_id` | `uuid` | yes | Becomes a foreign key to `change_requests`. |
| `created_at` | `timestamptz` | no | Defaults to `now()`. |

Indexes on `(principal_type, principal_id)` and on `role_id`.

### `role_activations`

When someone switched an eligible assignment on, and until when (migration `00012`,
spec §4.1). A row whose `expires_at` has passed is history; nothing removes it.

| Column | Type | Null | Notes |
|---|---|---|---|
| `id` | `uuid` | no | Primary key, generated. |
| `assignment_id` | `uuid` | no | Foreign key to `role_assignments`, deleted with it. |
| `user_id` | `uuid` | no | Who activated: for a group's assignment each member activates for themselves. Deleted with the user. |
| `reason` | `text` | no | Not empty. |
| `activated_at`, `expires_at` | `timestamptz` | no | `expires_at` is after `activated_at`. |

Index on `(assignment_id, user_id, expires_at)`.

## Groups

Iglu's own groups (spec §5.1), their members, links to Entra groups and GitHub teams,
and the policies attached to them.

### `groups`

One row per group. The built-in group `Everyone` is written from code each time the
server starts.

| Column | Type | Null | Notes |
|---|---|---|---|
| `id` | `uuid` | no | Primary key, generated. |
| `name` | `text` | no | 1 to 80 characters. Unique whatever the case (unique index on `lower(name)`). |
| `description` | `text` | no | Empty when there is none. |
| `is_builtin` | `boolean` | no | Built-in groups ship with Iglu and cannot be changed or deleted. |
| `cost_centre` | `text` | no | Empty when the group has none. |
| `version` | `integer` | no | Starts at 1 and goes up by one with every change. |
| `created_at` | `timestamptz` | no | When the group was made. |

### `group_owners`

One row per owner of a group. Every group that is not built in has at least one (the
server checks before it saves).

| Column | Type | Null | Notes |
|---|---|---|---|
| `group_id` | `uuid` | no | Foreign key to `groups`, deleted with it. |
| `user_id` | `uuid` | no | Foreign key to `users`; a person who owns a group cannot be deleted. |

Primary key `(group_id, user_id)`. Index on `user_id`.

### `group_parents`

One row per "this group is nested under that group". A group may have several parents.

| Column | Type | Null | Notes |
|---|---|---|---|
| `group_id` | `uuid` | no | The nested group. Foreign key to `groups`, deleted with it. |
| `parent_group_id` | `uuid` | no | The group it is nested under. Foreign key to `groups`; a group with groups under it cannot be deleted. |

Primary key `(group_id, parent_group_id)`. A group is never its own parent (a check
constraint); longer loops and chains of more than 5 groups are refused by the server
before it saves. Index on `parent_group_id`.

### `group_members`

One row per person added to a group by hand. People who are members through a linked
external group have no row here: they are read from `external_groups`.

| Column | Type | Null | Notes |
|---|---|---|---|
| `group_id` | `uuid` | no | Foreign key to `groups`, deleted with it. |
| `user_id` | `uuid` | no | Foreign key to `users`, deleted with them. |
| `expires_at` | `timestamptz` | yes | When the membership ends. NULL means until removed. A membership past its end no longer counts. |
| `added_by` | `uuid` | yes | Who added them. Foreign key to `users`, set to NULL when that person is deleted. |
| `added_at` | `timestamptz` | no | When they were added, or added again. |

Primary key `(group_id, user_id)`. Index on `user_id`.

### `group_external_links`

One row per Entra security group or GitHub team a group is linked to. Whoever holds
it, by a sign-in account that is switched on, is a member while they do.

| Column | Type | Null | Notes |
|---|---|---|---|
| `group_id` | `uuid` | no | Foreign key to `groups`, deleted with it. |
| `provider` | `text` | no | `microsoft`, `github` or `oidc`. |
| `group_ref` | `text` | no | The provider's permanent id, as in `external_groups.group_id`: the Entra object id or the GitHub team id. |
| `display_name` | `text` | no | For display only. Empty when none was given. |

Primary key `(group_id, provider, group_ref)`. Index on `(provider, group_ref)`.

### `role_groups_of(person uuid)`

A SQL function (migration `00015`) that returns the ids of the groups a person
counts in when a role is given to an Iglu group: groups they were added to by hand
and whose membership has not ended, groups linked to an Entra group their active
Microsoft account holds, and every group above those. Groups reached only through a
GitHub team are left out.

### `member_groups_of(person uuid)`

A SQL function (migration `00016`) that returns the ids of the groups a person is in
directly, for the scope of a role: groups they were added to by hand and whose
membership has not ended, and groups linked to an Entra group or GitHub team that an
active account of theirs holds. No groups above are included.

## Policies

### `policies`

One row per policy (migration `00017`): a named bundle of policy-field values that
grants or restricts (spec §5.1). The built-in policy `no-access` is written from code
the first time the server starts and attached to `Everyone` then.

| Column | Type | Null | Notes |
|---|---|---|---|
| `id` | `uuid` | no | Primary key, generated. |
| `name` | `text` | no | 1 to 80 characters. Unique whatever the case (unique index on `lower(name)`). |
| `description` | `text` | no | Empty when there is none. At most 500 characters. |
| `kind` | `text` | no | `grant` or `restrict` (check constraint). |
| `fields` | `jsonb` | no | Registry key → value, for only the fields the policy sets. Always an object (check constraint); each value is checked against the registry by the server before it saves. |
| `is_builtin` | `boolean` | no | Built-in policies ship with Iglu and cannot be changed or deleted. |
| `version` | `integer` | no | Starts at 1 and goes up by one with every change. |
| `created_at` | `timestamptz` | no | Defaults to `now()`. |
| `updated_at` | `timestamptz` | no | When it last changed. |

### `group_policies`

One row per policy attached to a group. It reaches the group's members and the members
of every group nested below it.

| Column | Type | Null | Notes |
|---|---|---|---|
| `group_id` | `uuid` | no | Foreign key to `groups`, deleted with it. |
| `policy_id` | `uuid` | no | Foreign key to `policies`; a policy attached to a group cannot be deleted. |

Primary key `(group_id, policy_id)`. Index on `policy_id`.

### `user_overrides`

One person's user override (spec §5.1): policy fields set for them after every
policy, with a reason and an optional end (migration `00020`). At most one per person;
a change replaces it.

| Column | Type | Null | Notes |
|---|---|---|---|
| `user_id` | `uuid` | no | Primary key; foreign key to `users`, deleted with them. |
| `fields` | `jsonb` | no | Registry key → value; a non-empty object, checked against the registry in code. |
| `reason` | `text` | no | 1 to 500 characters after trimming. |
| `expires_at` | `timestamptz` | yes | When it stops counting; null means until removed. |
| `version` | `integer` | no | Goes up by one with every change. |
| `updated_by` | `uuid` | yes | Who made the last change; set to null if they are deleted. |
| `created_at`, `updated_at` | `timestamptz` | no | |

### `access_requests`

A person's request for a locked feature (spec §5.5): one policy field's value for
some days (migration `00021`).

| Column | Type | Null | Notes |
|---|---|---|---|
| `id` | `uuid` | no | Primary key. |
| `user_id` | `uuid` | no | Who asked; foreign key to `users`, deleted with them. |
| `field` | `text` | no | A registry key; checked in code. |
| `value` | `jsonb` | no | The value asked for; checked against the registry in code. |
| `justification` | `text` | no | 1 to 1000 characters after trimming. |
| `days` | `integer` | no | 1 to 365; code also holds it to `access_requests.max_days`. |
| `status` | `text` | no | `pending`, `approved`, `denied` or `withdrawn`. |
| `decided_by` | `uuid` | yes | Who decided; set to null if they are deleted. |
| `decided_at` | `timestamptz` | yes | Set exactly when the request is no longer pending. |
| `note` | `text` | no | The decider's note, up to 500 characters; empty by default. |
| `created_at` | `timestamptz` | no | |

A unique index on `(user_id, field)` where `status = 'pending'` allows one open
request per person and field. An index on `created_at` of pending requests serves
the deciders' queue.

### `grants`

A temporary grant, created when an access request is approved (migration `00021`).
It counts in the person's entitlements until `expires_at`.

| Column | Type | Null | Notes |
|---|---|---|---|
| `id` | `uuid` | no | Primary key. |
| `user_id` | `uuid` | no | Foreign key to `users`, deleted with them. |
| `request_id` | `uuid` | no | Unique; foreign key to `access_requests`, deleted with it. |
| `field`, `value` | `text`, `jsonb` | no | Copied from the request. |
| `granted_by` | `uuid` | yes | Who approved; set to null if they are deleted. |
| `created_at` | `timestamptz` | no | |
| `expires_at` | `timestamptz` | no | After `created_at`: the approval time plus the request's days. |

Index on `(user_id, expires_at)`.

### `notify_entitlements()`

A trigger function (migration `00019`). After any statement that changes `groups`,
`group_parents`, `group_members`, `group_external_links`, `external_groups`,
`identities`, `policies`, `group_policies`, `settings`, `setting_ceilings` or
`user_overrides` (added in `00020`) or `grants` (added in `00021`), it sends
a notice on the channel `iglu_entitlements`. Every server instance listens there and
drops the entitlements it has cached (spec §5.3, §26).

### `audit_events`

The audit log (migration `00022`, spec §21). Append-only: a trigger refuses every
`UPDATE` and `TRUNCATE`, and the app's database user should have no `DELETE`
(`docs/ops/audit-grants.sql`). Rows form one SHA-256 chain:
`hash = SHA-256(prev_hash || canonical JSON of the row)`, written under
`pg_advisory_xact_lock`, so a changed, removed or reordered row breaks it.
Retention deletes old rows only through `audit_purge(upto)` (migration `00023`), a
`SECURITY DEFINER` function that refuses unless an `audit.checkpoint` event names
`upto` as its `last_id`, and never deletes a row newer than 30 days.

| Column | Type | Null | Notes |
|---|---|---|---|
| `id` | `bigint` | no | Identity, the chain's order. |
| `ts` | `timestamptz` | no | To the microsecond. |
| `actor_user_id` | `uuid` | yes | Null for Iglu's own actions. No foreign key: rows outlive people. |
| `actor_display_enc` | `bytea` | yes | The actor's name, sealed with their data key. |
| `actor_upn_hmac` | `bytea` | yes | HMAC-SHA-256 of the lower-case UPN, for lookups. |
| `actor_roles` | `text[]` | no | The actor's roles at the time. |
| `auth_provider` | `text` | no | `microsoft`, `github`, `oidc`, `breakglass`, `cli` or empty. |
| `session_id` | `text` | no | Empty when there was no session. |
| `action` | `text` | no | Dotted, from `docs/audit-events.md`. |
| `target_type`, `target_id` | `text` | no | Empty when there is no target. |
| `outcome` | `text` | no | `success`, `failure` or `denied`. |
| `ip_enc`, `user_agent_enc` | `bytea` | yes | Sealed with the actor's data key. |
| `request_id` | `text` | no | The `X-Request-ID`. |
| `details_json` | `jsonb` | no | An object; no personal data, tokens or secret values. |
| `prev_hash`, `hash` | `bytea` | no | 32 bytes each; `hash` is unique. |

Indexes on `ts`, `(actor_user_id, ts)`, `(action, ts)` and `(target_type, target_id, ts)`.

### `user_data_keys`

Each person's data key (migration `00022`, spec §21.1): 32 random bytes sealed by
the keyring, made the first time an audit event names them. Deleting the row
crypto-shreds their sealed audit fields; the chain still verifies.

| Column | Type | Null | Notes |
|---|---|---|---|
| `user_id` | `uuid` | no | Primary key; foreign key to `users`, deleted with them. |
| `key_enc` | `bytea` | no | Sealed with the keyring, bound to the user ID. |
| `created_at` | `timestamptz` | no | |

### `server_keys`

Server-wide keys made on first use and sealed by the keyring (migration `00022`).
So far only `audit.upn_hmac`, the key of the UPN lookup index.

| Column | Type | Null | Notes |
|---|---|---|---|
| `name` | `text` | no | Primary key. |
| `key_enc` | `bytea` | no | Sealed with the keyring, bound to the name. |
| `created_at` | `timestamptz` | no | |

## Notifications

### `notifications`

One notice for one person (migration `00024`, spec §22). Kinds come from
`internal/notify`.

| Column | Type | Null | Notes |
|---|---|---|---|
| `id` | `uuid` | no | Primary key, generated. |
| `user_id` | `uuid` | no | Who it is for; foreign key to `users`, deleted with them. |
| `kind` | `text` | no | Dotted, such as `access_request.pending`. |
| `title` | `text` | no | 1 to 200 characters. |
| `body` | `text` | no | Up to 2000 characters; empty by default. |
| `link` | `text` | no | Empty, or a path inside Iglu (starts with one `/`). |
| `severity` | `text` | no | `info`, `warning` or `critical`. |
| `created_at` | `timestamptz` | no | |
| `read_at` | `timestamptz` | yes | Null while unread. |

Indexes on `(user_id, created_at DESC, id DESC)` for the list, and on `user_id`
of unread rows for the count.

### `notification_mutes`

The kinds a person has muted (migration `00024`). Code refuses to mute a critical
kind, and a critical notice is delivered whatever this table says.

| Column | Type | Null | Notes |
|---|---|---|---|
| `user_id` | `uuid` | no | Foreign key to `users`, deleted with them. |
| `kind` | `text` | no | Primary key with `user_id`. |

### `notification_reminders`

Timed notices already sent (migration `00025`): one row per subject and stage, such
as `role_assignment:<id>/7d` or `grant:<id>/24h`. The row and the notices are written
in one transaction, so each timed notice goes out once across instances.

| Column | Type | Null | Notes |
|---|---|---|---|
| `key` | `text` | no | Primary key, 1 to 200 characters. |
| `sent_at` | `timestamptz` | no | |

## Igloos

### `igloos`

One igloo (migration `00026`, spec §27). Every column of the spec's list is there;
those whose feature is not built yet keep an empty default.

| Column | Type | Null | Notes |
|---|---|---|---|
| `id` | `uuid` | no | Primary key. |
| `short_id` | `text` | no | Generated by `iglu_short_id(id)`: 12 lowercase base32 characters (`a`–`z`, `2`–`7`) from the first 60 bits of `id`, unique (migration `00035`; before it, the first 8 hex digits). The workspace host name `<short_id>.<IGLU_WORKSPACE_DOMAIN>` and the container tag `iglu-<short_id>`. |
| `owner_id` | `uuid` | no | References `users`. |
| `name` | `text` | no | `^[a-z0-9][a-z0-9-]{1,62}[a-z0-9]$`, unique among the owner's igloos (index `igloos_owner_name`, migration `00033`). |
| `description` | `text` | no | Up to 500 characters. |
| `kind` | `text` | no | `normal` or `pr`. |
| `workspace_kind` | `text` | no | `lxc`, `vm_linux` or `vm_windows`. |
| `node` | `text` | no | The Proxmox node it runs on. |
| `apps_json`, `gpu_json`, `pr_ref_json`, `repo_refs_json`, `quarantine_json`, `settings_json` | `jsonb` | no | Filled by their features. |
| `template_id`, `template_version` | `text` | no | The template it was cloned from. |
| `moved_from` | `uuid` | yes | "Move to new template" (migration `00301`, §12.7): the igloo whose work folder this one copies at its first configure. References `igloos`, set null when that igloo is deleted; cleared if the copy fails. |
| `runtimes_json` | `jsonb` | no | The language versions chosen in the dialog (migration `00304`, §12.22): `{lang: {"version", "source": "policy"\|"user"}}`. The first configure installs them and records each in `igloo_runtimes`. Default `{}`. |
| `wait_action` | `text` | yes | Waiting for capacity (migration `00112`, §5.8, §12.9, D-236): `create` (the igloo is `waiting`), `start` or `resume` (it stays stopped or saved). Null when it does not wait. The queue is every igloo with one, oldest `wait_since` first. |
| `wait_save_point` | `text` | yes | The save point a waiting resume restores. |
| `wait_group_id` | `uuid` | yes | The group whose pooled quota it waits for. References `groups`, set null on delete. |
| `wait_reason` | `text` | no | The words its owner sees, such as "Waiting for team capacity: Quant Developers is using 62 of 64 cores." |
| `restore_from` | `text` | yes | The backup it came from (migration `00116`, §15.3, D-245): a Proxmox backup volume id. Set when an igloo is made from a backup, or restored in place; its first configure then keeps the restored disk instead of cloning. |
| `wait_since`, `wait_until` | `timestamptz` | yes | When it started waiting, and when it gives up (`capacity.queue_timeout_minutes`). Set exactly when `wait_action` is. |
| `wait_priority` | `smallint` | no | Its band in the queue (migration `00115`, D-242): 2 promoted by an admin, 1 its owner is in a priority group, 0 otherwise. |
| `save_points_bytes` | `bigint` | no | What its save points take on the node's disk, as iglu-hostd last measured it (migration `00571`, §5.8, D-605). Counts against disk quotas. |
| `vmid` | `integer` | yes | The Proxmox container id, unique, given from `cluster.pve_vmid_range` under an advisory lock. |
| `ip`, `mac` | `inet`, `macaddr` | yes | Its static address (§7). |
| `status` | `text` | no | `waiting` (a new igloo waiting for capacity, D-236), `queued`, `creating`, `starting`, `configuring`, `cloning`, `running`, `stopping`, `stopped`, `saving`, `saved`, `restoring`, `moving` (a drain moving it to another node, D-248), `archived`, `quarantined`, `error` or `deleting`. |
| `status_at` | `timestamptz` | no | When `status` last changed; finds igloos stuck in a transitional state. |
| `status_detail`, `error` | `text` | no | The step in progress; the readable reason for `error`. |
| `settings_hash` | `text` | no | Hash of the agent configuration last applied (§12.4); the reconcile loop compares it (§12.5). |
| `billing_group_id` | `uuid` | yes | Billing group (§5.8, §14.2): the group whose grant gave the most cores, or one of the owner's own groups when no group's grant set them, set at create. |
| `agent_token_hash` | `bytea` | yes | Hash of the agent's token (§12.3). |
| `agent_control_sealed` | `bytea` | yes | The token Iglu presents to the agent, sealed with `IGLU_ENC_KEYS` (§12.4; the agent keeps only its hash). |
| `agent_cert_fingerprint`, `agent_version` | `text` | no | The agent's pinned certificate and version. |
| `legal_hold` | `boolean` | no | Blocks deletion (§12.8). |
| `saved_at` | `timestamptz` | yes | Last Finish. |
| `archive_ref` | `text` | no | Where its cold archive is. |
| `created_at`, `last_active_at` | `timestamptz` | no | `last_active_at` is the last use of the workspace (requests other than health polls, WebSocket messages larger than a heartbeat), written at most once a minute per igloo; a start also sets it, and idle stop counts from it. |
| `expires_at` | `timestamptz` | yes | End of its lifetime. |
| `finish_after_jobs` | `jsonb` | yes | The Finish its owner asked for once its jobs have ended (migration `00600`, §12.8). Null for none. |
| `policy_versions_json` | `jsonb` | no | The policies and versions that shaped the owner's entitlements at the last reconcile, `[{id, name, version}]` (migration `00103`, D-209). |

### `igloo_events`

What happened to an igloo, for its event log.

| Column | Type | Null | Notes |
|---|---|---|---|
| `id` | `bigserial` | no | Primary key. |
| `igloo_id` | `uuid` | no | References `igloos`, deleted with it. |
| `ts` | `timestamptz` | no | |
| `kind` | `text` | no | Dotted, such as `recovery.error`. |
| `data_json` | `jsonb` | no | No secrets. |

### `jobs`

What a person asks an igloo of theirs to run (migration `00600`, spec §23). A trigger
keeps its name in `search_index`.

| Column | Type | Null | Notes |
|---|---|---|---|
| `id` | `uuid` | no | Primary key. |
| `igloo_id`, `owner_id` | `uuid` | no | Its igloo and that igloo's owner; the job is deleted with either. |
| `name` | `text` | no | 1 to 80 characters, unique in the igloo whatever the case. |
| `type` | `text` | no | `run_now`, `scheduled` or `notebook`. |
| `argv_json` | `jsonb` | yes | The program and its arguments as a list, never a shell line. Null for a notebook. |
| `notebook_path`, `params_json` | `text`, `jsonb` | yes, no | The notebook under the work folder, and its parameters. |
| `workdir` | `text` | no | The folder it runs in, `/home/dev/work` or one inside it. |
| `env_json` | `jsonb` | no | Variables that are not secrets. |
| `schedule_cron`, `tz` | `text` | no | A five-field cron line, empty for none, and its IANA time zone. |
| `starts_on`, `ends_on` | `date` | yes | The first and last day of the schedule, in `tz`. |
| `timeout_minutes` | `integer` | no | When a run is stopped. |
| `concurrency` | `text` | no | `skip` or `queue`: what a new run does while one goes on. |
| `after_run` | `text` | no | `keep_running`, `return_to_previous` or `save_and_stop`. |
| `notify_on` | `text[]` | no | Any of `success` and `failure`. |
| `output_files` | `text[]` | no | Patterns of the files a run lists when it ends. |
| `enabled` | `boolean` | no | Whether its schedule is on. |
| `next_run_at` | `timestamptz` | yes | When it runs next; null when nothing is due. |
| `created_at`, `updated_at` | `timestamptz` | no | |

### `job_runs`

Each run of a job (migration `00600`, spec §23.1), kept `jobs.log_retention_days` after it
ended, and longer while its owner has an igloo on legal hold. `(job_id, due_at)` is
unique, so a time of a schedule runs once however many servers look.

| Column | Type | Null | Notes |
|---|---|---|---|
| `id` | `uuid` | no | Primary key; the igloo's unit is `iglu-job-<id>`. |
| `job_id`, `igloo_id`, `owner_id` | `uuid` | no | The run is deleted with any of them. |
| `status` | `text` | no | `queued`, `starting`, `running`, then `succeeded`, `failed`, `timed_out`, `cancelled` or `skipped`. |
| `reason` | `text` | no | Why it waits, was skipped, was cancelled or failed. |
| `trigger` | `text` | no | `manual`, `schedule` or `api`. |
| `due_at` | `timestamptz` | yes | The time of the schedule it is for. |
| `queued_at` | `timestamptz` | no | |
| `started_at`, `ended_at` | `timestamptz` | yes | `ended_at` is set exactly when the status is a final one. |
| `exit_code` | `integer` | yes | |
| `log_ref` | `text` | no | The log's path in the igloo; Iglu keeps no copy. |
| `output_files_json` | `jsonb` | no | `[{path, bytes}]`, up to 200. |
| `heartbeat_at` | `timestamptz` | yes | When its igloo last said it goes on. |
| `igloo_was` | `text` | no | The igloo's status when the run was asked for: what "return to previous" goes back to. |
| `start_asked_at` | `timestamptz` | yes | When Iglu asked for the igloo to start for it. |
| `sent_at` | `timestamptz` | yes | When it was last sent to the igloo's agent. |
| `settled_at` | `timestamptz` | yes | When what its job wants done afterwards was done. |

### `igloo_orphans`

Containers tagged `iglu` that no igloo owns, found by the startup recovery pass
(spec §12.1). Iglu never deletes them; a row goes when the container is gone or an
igloo owns it.

| Column | Type | Null | Notes |
|---|---|---|---|
| `vmid` | `integer` | no | Primary key. |
| `node`, `name`, `tags` | `text` | no | As Proxmox reports them. |
| `first_seen`, `last_seen` | `timestamptz` | no | |

### `internal_ca`

Iglu's internal certificate authority (migration `00029`, spec §12.3). One row.

| Column | Type | Null | Notes |
|---|---|---|---|
| `id` | `smallint` | no | Always 1. |
| `cert_pem` | `text` | no | The CA certificate; `iglu-admin internal-ca` prints it. |
| `key_sealed` | `bytea` | no | The private key, sealed with `IGLU_ENC_KEYS`. |
| `created_at` | `timestamptz` | no | |

### `templates`

Igloo templates (migration `00028`, spec §12.7), one row per built version. Key
`(id, version)`; `id` is what `igloos.template_id` and the `igloos.allowed_templates`
policy name.

| Column | Type | Null | Notes |
|---|---|---|---|
| `id` | `text` | no | Lower-case letters, digits and hyphens. |
| `version` | `text` | no | Such as `2026.12.1`. |
| `name`, `description`, `flavour` | `text` | no | |
| `build_id` | `text` | no | Empty until registration (14d). |
| `status` | `text` | no | `current`, `deprecated` or `blocked`; no new igloo from a blocked one. |
| `vmid` | `integer` | no | The template container on Proxmox. |
| `built_at` | `timestamptz` | no | |
| `agent_version` | `text` | no | |
| `package_manifest_json`, `vuln_summary_json` | `jsonb` | no | `{}` until scanned. |
| `sbom_ref` | `text` | no | |
| `scanned_at` | `timestamptz` | yes | |
| `min_role` | `text` | no | |
| `enrol_key_hash` | `bytea` | yes | SHA-256 of the enrolment key, set by `iglu-admin template register` (§12.3). |
| `blocked_at` | `timestamptz` | yes | When the version was blocked. Igloos on it run until `igloos.blocked_template_grace_days` after it (§12.7). Whatever blocks a version sets it. |
| `node_labels` | `text[]` | no | Labels a node needs to run its igloos (migration `00117`, §15.3, D-247), from `template register --node-labels`. |

### `runtimes`

The runtime catalogue (migration `00302`, spec §12.22), one row per language or tool
version. Key `(lang, version)`.

| Column | Type | Null | Notes |
|---|---|---|---|
| `lang` | `text` | no | Such as `python`, `node` or `ruff`. |
| `version` | `text` | no | Such as `3.12.8`. |
| `status` | `text` | no | `current`, `supported`, `deprecated` or `blocked`. |
| `artifact_ref` | `text` | no | Where the artifact is in the runtime store. |
| `sha256` | `text` | no | The artifact's checksum, checked against upstream's at import. |
| `signature_ok` | `boolean` | no | Upstream signs it and the signature checked out. |
| `eol_date` | `date` | yes | Upstream's end-of-life date. |
| `notes` | `text` | no | |
| `published_at`, `published_by` | `timestamptz`, `uuid` | yes | When and by whom it was published (first marked current or supported). Unpublished versions are offered to no igloo. `published_by` references `users`. |
| `change_request_id` | `uuid` | yes | The change request that published or blocked it, once change approval exists (§13.1). |
| `blocked_at` | `timestamptz` | yes | When it was first blocked; the grace period counts from here. |
| `created_at` | `timestamptz` | no | |
| `scan_json`, `scanned_at` | `jsonb`, `timestamptz` | yes | The vulnerability scan taken at import (migration `00303`): the same summary as a template's `vuln_summary_json`. Publishing needs one. |

### `igloo_runtimes`

The runtime versions installed in each igloo (migration `00302`, spec §27). Key
`(igloo_id, lang, version)`; `(lang, version)` references `runtimes`, and rows go with
their igloo.

| Column | Type | Null | Notes |
|---|---|---|---|
| `source` | `text` | no | `policy`, `repo` or `user`: why it was installed. |
| `installed_at` | `timestamptz` | no | |

### `ip_allocations`

Static igloo addresses (migration `00027`, spec §7.1). A row is active until
`released_at` is set; a released address cools down for 10 minutes. A partial unique
index on active addresses, and an advisory lock around allocation, keep two igloos
from sharing one. Migration `00027` also makes `igloos.mac` unique.

| Column | Type | Null | Notes |
|---|---|---|---|
| `id` | `bigserial` | no | Primary key. |
| `ip` | `inet` | no | Unique while `released_at` is null. |
| `igloo_id` | `uuid` | yes | References `igloos`; set to null if the igloo row goes. |
| `allocated_at` | `timestamptz` | no | |
| `released_at` | `timestamptz` | yes | Start of the cool-down. |

### `idempotency_keys`

Answers to igloo actions sent with an `Idempotency-Key` header (migration `00031`,
spec §12.1). For 24 hours the same key from the same person gets the first answer back
instead of acting again. Older rows are deleted the next time that person sends a key.

| Column | Type | Null | Notes |
|---|---|---|---|
| `user_id`, `key` | `uuid`, `text` | no | Primary key. `user_id` references `users`, deleted with it. The key is 1 to 255 printable ASCII characters. |
| `operation`, `target` | `text` | no | What the key was first used for (such as `stop` and the igloo id). Another use of the key is refused. |
| `status` | `integer` | no | The answer's HTTP status; 0 while the first request runs. |
| `body` | `bytea` | yes | The answer's JSON body. |
| `created_at` | `timestamptz` | no | |

### `igloo_presets`

A person's named sets of new-igloo choices (migration `00034`, spec §6), at most five
each. Settings are kept as chosen; they are checked against the person's entitlements
when saved and again by the dialog when used.

| Column | Type | Null | Notes |
|---|---|---|---|
| `id` | `uuid` | no | Primary key. |
| `user_id` | `uuid` | no | References `users`, deleted with it. Unique with `name`. |
| `name` | `text` | no | 1 to 60 characters. Saving under an existing name replaces that preset. |
| `template_id` | `text` | no | The template chosen; empty for none. |
| `settings` | `jsonb` | no | An object of igloo setting keys and values. |
| `updated_at` | `timestamptz` | no | |

### `workspace_tickets`

One-time tickets from Open on the main origin to the workspace host (migration `00035`,
spec §20). A ticket lasts 30 seconds and is burnt by its first use.

| Column | Type | Null | Notes |
|---|---|---|---|
| `hash` | `bytea` | no | Primary key: the SHA-256 of the ticket. The ticket itself is never stored. |
| `user_id` | `uuid` | no | References `users`, deleted with it. |
| `session_hash` | `bytea` | no | The main session it was minted in. References `sessions (id_hash)`, deleted with it. |
| `igloo_id` | `uuid` | no | References `igloos`, deleted with it. |
| `agent_hash` | `bytea` | no | SHA-256 of the browser's User-Agent; the ticket works only from the same one. |
| `expires_at` | `timestamptz` | no | Expired tickets are deleted when the next one is minted. |

### `workspace_sessions`

What a workspace host's cookie stands for (migration `00035`, spec §20): one igloo, for
at most 8 hours, and only while the main session it came from lasts (deleted with it,
so signing out or an ended session ends it too).

| Column | Type | Null | Notes |
|---|---|---|---|
| `hash` | `bytea` | no | Primary key: the SHA-256 of the cookie's token. |
| `user_id` | `uuid` | no | References `users`, deleted with it. |
| `session_hash` | `bytea` | no | References `sessions (id_hash)`, deleted with it. |
| `igloo_id` | `uuid` | no | References `igloos`, deleted with it. |
| `expires_at` | `timestamptz` | no | Indexed. |

### `break_glass`

The one break-glass account (migration `00036`, spec §4). At most one row; see
[Break-glass account](admin/break-glass.md).

| Column | Type | Null | Notes |
|---|---|---|---|
| `only_row` | `boolean` | no | Primary key, always `true`, so there is never a second row. |
| `user_id` | `uuid` | no | The "Break-glass admin" user. References `users`, unique. |
| `totp_secret_enc` | `bytea` | no | The TOTP key, encrypted with `IGLU_ENC_KEYS` and resealed by `iglu-admin rotate-keys`. |
| `password_hash` | `bytea` | yes | SHA-256 of the current one-time password; cleared once it is used. |
| `enabled_until` | `timestamptz` | yes | The end of the window; null when off. |
| `last_step` | `bigint` | no | The last TOTP time step used, so no code works twice. |

### `change_requests`

Changes to the control plane that wait for a second person, or that applied at
once and are kept for the record (migration `00100`, spec §13.1). See
[Change approval](admin/change-approval.md).

| Column | Type | Null | Notes |
|---|---|---|---|
| `id` | `uuid` | no | Primary key. |
| `author_id` | `uuid` | yes | Who proposed it. References `users`, set to null if the user is deleted; moved by an account merge. |
| `author_provider` | `text` | no | The provider of the session it was proposed in; roles count only in some. |
| `kind` | `text` | no | The kind of object it changes, such as `policy`. |
| `target_id` | `text` | no | Which object; empty for a new one until it applies. |
| `operation`, `method`, `path`, `body` | `text`, `text`, `text`, `jsonb` | body only | The API request it runs, as its author sent it (D-202). |
| `before_json`, `after_json` | `jsonb` | yes | The object before and with the change, as the API shows it. |
| `reason` | `text` | no | The author's reason, at most 1000 characters. |
| `impact_json` | `jsonb` | yes | The impact analysis (slice 7d). |
| `status` | `text` | no | `pending`, `approved`, `rejected`, `applied`, `expired` or `withdrawn`. |
| `mode` | `text` | no | `four_eyes`, or how it applied at once: `off`, `bootstrap` or `emergency`. |
| `stale_reason` | `text` | no | Not empty once it can no longer apply as written. |
| `created_at`, `expires_at` | `timestamptz` | no | A pending request expires at `expires_at`. |
| `decided_by`, `decided_at`, `decision_comment` | `uuid`, `timestamptz`, `text` | first two | Who approved or rejected it, when and why. |
| `applied_at` | `timestamptz` | yes | When it applied. |
| `reviewed_by`, `reviewed_at`, `review_comment` | `uuid`, `timestamptz`, `text` | first two | The retrospective review of an emergency or bootstrap change (migration `00101`). |

### `change_approval_state`

One row once bootstrap mode has ended, which it does for good (migration `00100`,
spec §13.1).

| Column | Type | Null | Notes |
|---|---|---|---|
| `one` | `boolean` | no | Primary key, always `true`. |
| `bootstrap_ended_at` | `timestamptz` | no | When a second person could first approve. |

### `object_versions`

An immutable copy of a versioned object after each applied change (migration
`00102`, spec §13.2, D-207). A trigger refuses every update and delete, except
clearing `applied_by` when that user is deleted.

| Column | Type | Null | Notes |
|---|---|---|---|
| `object_type`, `object_id`, `version` | `text`, `text`, `integer` | no | Primary key. `version` is the object's own version number where it has one, otherwise the next. |
| `json` | `jsonb` | yes | The object as its view showed it after the change; null for the version a delete made. |
| `change_request_id` | `uuid` | yes | The change request that applied it; null for a change that needed none. References `change_requests`. |
| `applied_by` | `uuid` | yes | Whose change it was. References `users`, set to null if the user is deleted. |
| `applied_at` | `timestamptz` | no | When it applied. |

### `config_signing_keys`

Iglu's Ed25519 keys for signing configuration bundles (migration `00105`,
spec §13.4, D-214). One key is in use at a time; retired keys stay so
bundles they signed still verify.

| Column | Type | Null | Notes |
|---|---|---|---|
| `id` | `text` | no | Primary key: the first 16 hex digits of the public key's SHA-256. |
| `public_key` | `bytea` | no | 32 bytes. |
| `private_key_sealed` | `bytea` | no | The private key's seed, sealed with the server's keyring (`IGLU_ENC_KEYS`). |
| `created_at` | `timestamptz` | no | |
| `retired_at` | `timestamptz` | yes | Null for the key in use; a unique index allows one. |

### `config_exports`

Every configuration bundle made (migration `00106`, spec §13.4, D-220).

| Column | Type | Null | Notes |
|---|---|---|---|
| `id` | `uuid` | no | Primary key. |
| `selection_json` | `jsonb` | no | The manifest's selection. |
| `scope_json` | `jsonb` | no | `global`, `scoped` (with the cost centres and groups the exporter's `config.export` covers) or `personal` (with the owner). |
| `sha256` | `text` | no | Of the bundle. |
| `created_by` | `uuid` | yes | Who made it; null for a scheduled backup, or once the person is deleted. |
| `created_at` | `timestamptz` | no | |
| `path` | `text` | no | Where a scheduled backup wrote it; empty for a download. |

### `config_imports`

Configuration bundles uploaded for import (migration `00107`, spec §13.4, D-221).
A `validated` row is deleted after 30 days.

| Column | Type | Null | Notes |
|---|---|---|---|
| `id` | `uuid` | no | Primary key; the import names it. |
| `bundle` | `bytea` | no | The uploaded zip, at most 64 MB. |
| `manifest_json` | `jsonb` | no | Its manifest. |
| `diff_json` | `jsonb` | no | The dry run's findings: signature, problems, warnings, objects with their actions, mappings, redacted settings. |
| `mapping_json` | `jsonb` | no | The admin's choices on import; `{}` until then. |
| `change_request_id` | `uuid` | yes | The change request that applies it. |
| `status` | `text` | no | `validated`, `proposed` or `applied`; a rejected or withdrawn import reads its change request's status (D-222). |
| `created_by` | `uuid` | yes | Who uploaded it; null once the person is deleted. |
| `created_at` | `timestamptz` | no | |

### `igloo_definitions`

Igloo configurations in the "saved definition" state (migration `00108`,
spec §13.4, D-224; `sites_json`, its hosted sites, since `00541`, and `jobs_json`, its
jobs, since `00601`): imported from a bundle or a settings file, never built
until their owner provisions them.

| Column | Type | Null | Notes |
|---|---|---|---|
| `id` | `uuid` | no | Primary key. |
| `owner_id` | `uuid` | no | Whose it is; unique with `name`. |
| `name` | `text` | no | An igloo name; provisioning uses it. |
| `description` | `text` | no | Up to 500 characters. |
| `template_id` | `text` | no | Empty when it names none. |
| `settings_json` | `jsonb` | no | Igloo settings as imported, redacted values left out; checked when provisioned. |
| `created_by` | `uuid` | yes | Who saved or imported it; null once the person is deleted. |
| `created_at` | `timestamptz` | no | |

### `access_review_campaigns`

An access review (migration `00104`, spec §13.3, D-211). A recurring review
schedules its next run, pointing back at it, when it starts.

| Column | Type | Null | Notes |
|---|---|---|---|
| `id` | `uuid` | no | Primary key. |
| `name` | `text` | no | 1 to 200 characters. |
| `scope_group_ids` | `uuid[]` | yes | The groups whose direct members are reviewed; null reviews everything (memberships, overrides, temporary grants and role assignments). |
| `reviewer_rule` | `text` | no | `group_owners`, `managers` or `named_users`. |
| `reviewer_ids` | `uuid[]` | no | The reviewers of a `named_users` review. |
| `cadence` | `text` | no | `one_off`, `quarterly`, `semiannual` or `annual`. |
| `start_at`, `due_at` | `timestamptz` | no | `due_at` comes after `start_at`. |
| `auto_action_on_no_response` | `text` | no | `keep` or `remove`: what happens to unanswered items at the close. |
| `status` | `text` | no | `scheduled`, `open` or `closed`. |
| `previous_id` | `uuid` | yes | The review this one repeats; unique. |
| `created_by` | `uuid` | yes | References `users`. A removal nobody decided is made in this person's name. |
| `created_at`, `started_at`, `closed_at` | `timestamptz` | | |

### `access_review_items`

One access to keep or remove, listed when its review starts.

| Column | Type | Null | Notes |
|---|---|---|---|
| `id` | `uuid` | no | Primary key. |
| `campaign_id` | `uuid` | no | References `access_review_campaigns`, deleted with it. |
| `subject_type` | `text` | no | `membership`, `external_member` (for information: a linked group makes them a member), `override`, `grant`, `role_assignment`, `barrier_crossing` (a wall crossing in force; migration `00110`, D-233), `pending_member`, `data_grant` or `site` (shared firm-wide for over 30 days; migration `00540`). |
| `subject_id` | `text` | no | The group of a membership, the person of an override, or the grant, role assignment, crossing, data access grant or site. |
| `group_id` | `uuid` | yes | The group it is listed under. |
| `user_id` | `uuid` | yes | Whose access; null for a role given to a group. |
| `reviewer_id` | `uuid` | yes | Who decides. Null leaves it to everyone holding `reviewer_pool` for the whole organisation. |
| `reviewer_pool` | `text` | no | `access_requests.decide` (the helpdesk) or `roles.assign` (role assignments). |
| `decision` | `text` | yes | `keep` or `remove`. A removal decided by a person has a reason. |
| `reason`, `decided_by`, `decided_at` | | | `decided_by` is null for a decision the review's rule made. |
| `applied_at`, `apply_error` | `timestamptz`, `text` | | When a removal took effect, or why it could not. |
### `group_quotas`

A group's pooled quotas (migration `00111`, spec §5.8, D-234). A group with no
row has no pooled limits. An igloo counts against its billing group and every
group above it.

| Column | Type | Null | Notes |
|---|---|---|---|
| `group_id` | `uuid` | no | Primary key; references `groups`, deleted with it. |
| `running_cores`, `running_memory_gb`, `running_igloos` | `integer` | yes | Limits on running igloos; null means no limit. |
| `total_disk_gb` | `integer` | yes | Disk of every igloo that is not archived or being deleted. |
| `gpus` | `integer` | yes | GPUs of running igloos. |
| `team_templates` | `integer` | yes | Most team templates of the group and those below it (spec §12.16). |
| `sites` | `integer` | yes | Hosted sites not ended; a new one is refused past it. |
| `version` | `integer` | no | Starts at 1; a change names the version it replaces. |
| `updated_by` | `uuid` | yes | References `users`. |
| `change_request_id` | `uuid` | yes | The change request that made the current values. |
| `updated_at` | `timestamptz` | no | |

### `group_quota_samples`

What each group with quotas used, every five minutes (migrations `00113` and `00505`, §5.8,
D-238), for the group page's 30-day history and the 90% rule. Kept 30 days.

| Column | Type | Null | Notes |
|---|---|---|---|
| `group_id` | `uuid` | no | References `groups`, deleted with it. With `at`, the primary key. |
| `at` | `timestamptz` | no | The minute it was taken. |
| `running_cores`, `running_memory_mb`, `running_igloos`, `total_disk_gb`, `gpus`, `sites` | `integer` | no | Use counted over the group and every group below it. |

## Capacity

### `capacity_nodes`

Each Proxmox node's size as the capacity sampler last read it (migration `00114`,
§12.9, D-240). Admission locks these rows while it checks a commitment.

| Column | Type | Null | Notes |
|---|---|---|---|
| `node` | `text` | no | Primary key. |
| `online` | `boolean` | no | Only online nodes count. |
| `cores`, `memory_mb` | `integer`, `bigint` | no | The node's physical size. |
| `storage_gb`, `storage_used_gb` | `bigint` | no | The igloo storage (`cluster.pve_storage`) on the node. |
| `sampled_at` | `timestamptz` | no | Rows the cluster stops listing are deleted at the next sample. |
| `state` | `text` | no | Admin → Cluster (migration `00117`, §15.3, D-246): `active`, `draining` or `maintenance`. Offline is not stored: a node not seen online for 2 minutes shows as `offline`. |
| `state_reason`, `state_at` | `text`, `timestamptz` | no, yes | Why and when an admin last changed the state. |
| `labels` | `text[]` | no | Labels such as `gpu`, `windows` or `fast-disk`, at most 20, which placement matches. |
| `gpus` | `integer` | no | No longer read: the count comes from the table `gpus`. A later release drops it (docs/compatibility.md). |
| `storage_ids` | `text[]` | no | The Proxmox storages on the node, from each sample. |
| `shared_storage_ids` | `text[]` | no | Of those, the ones Proxmox marks shared: an igloo on one moves without copying its disk. |
| `template_vmids` | `integer[]` | no | The templates on the node: where a new igloo is cloned before any move. |
| `last_seen` | `timestamptz` | yes | The last sample that found the node online. |
| `drain_at` | `timestamptz` | yes | While draining (migration `00118`, §15.3, D-248): when running igloos start moving, 10 minutes after their owners were told, or at once when urgent. |
| `drain_note` | `text` | no | While draining or recovering: why the next igloo could not move, such as no node with room; at most 500 characters. |
| `recover_at` | `timestamptz` | yes | When an admin confirmed this failed node powered off and started recovering its igloos (D-251); cleared once none is left or the node is back. |

### `storage_checks`

What the last encryption check of each host found (migration `00700`, §18, D-700): one row per
Proxmox storage and per folder. Reports come from iglu-hostd or from
`iglu-admin storage import-check`. A row counts for 7 days and is deleted after 30.

| Column | Type | Null | Notes |
|---|---|---|---|
| `node`, `kind`, `name` | `text` | no | Primary key: the host, `storage` or `path`, and the storage's name or the folder's path on that host. |
| `type` | `text` | no | The storage's type, such as `zfspool`. |
| `marker` | `text` | no | What Iglu wrote into its own folder (`.iglu-volume`), which tells that folder apart from others. |
| `encrypted`, `cipher`, `keys_loaded` | `boolean`, `text`, `boolean` | no | The finding. |
| `detail` | `text` | no | What was looked at, or what is wrong. |
| `source` | `text` | no | `node` or `import`. |
| `checked_at` | `timestamptz` | no | When the check ran on the host. |

### `capacity_samples`

The cluster's size, committed and used capacity every minute (migration `00114`,
§12.9, D-240). Kept 90 days; after 7 days minutes fold into hours.

| Column | Type | Null | Notes |
|---|---|---|---|
| `at`, `hourly` | `timestamptz`, `boolean` | no | Together the primary key. `hourly` rows hold the highest value in the hour. |
| `cores`, `cores_committed`, `cores_used` | `integer`, `integer`, `real` | no | Physical cores, cores given to running igloos, cores busy. |
| `memory_mb`, `memory_committed_mb`, `memory_used_mb` | `bigint` | no | |
| `disk_gb`, `disk_committed_gb`, `disk_used_gb` | `bigint` | no | Igloo storage size, disks given to igloos, space used. |
| `running_igloos` | `integer` | no | |

## Status page

### `status_overrides`

An admin's state for one component of the status page (migration `00201`, spec
§19.6). Only rows that have not ended count.

| Column | Type | Null | Notes |
|---|---|---|---|
| `component` | `text` | no | Primary key: `sign-in`, `egress`, `node-2` and so on. |
| `state` | `text` | no | `operational`, `degraded`, `outage` or `maintenance`. |
| `message` | `text` | no | Plain text, at most 280 characters, shown to everyone who sees the page. |
| `expires_at` | `timestamptz` | yes | When the override ends by itself; null means until cleared. |
| `set_by` | `uuid` | yes | The admin, `users(id)`; null once they are deleted. |
| `set_at` | `timestamptz` | no | When it was set. |

### `status_incidents`, `status_incident_updates`

Incidents and scheduled maintenance posted on the status page, and the updates added to
them (migration `00202`). `kind` is `incident` or `maintenance`; `impact` is
`degraded`, `outage` or `maintenance` (always `maintenance` for maintenance);
`components` holds component ids; `body` is markdown. An incident is in force from
`starts_at` until `resolved_at`; maintenance between `starts_at` and `ends_at` unless
resolved early. `version` counts changes. `created_by` points at `users(id)`, null once
deleted. Updates hold `incident_id`, `body`, `created_by` and `created_at`, and go with
their post.

### `status_days`

One row per component and UTC day: `minutes` measured, and how many were `degraded`,
`outage` or `maintenance` (migration `00202`). `name` is the component's shown name. Rows
older than 90 days are deleted as new minutes are recorded.

### `barriers`, `barrier_sides`

Information barriers (migration `00109`, spec §5.9, D-227). A barrier has a `name`
(unique whatever the case), `description`, `mode` (`block` or `crossing_required`),
`owner_id` (null once that user is deleted), `enabled` and `version`. `barrier_sides`
holds one row per group on side `a` or `b`; its `group_id` restricts deleting the group,
and the rows go with their barrier.

### `barrier_crossings`

Time-boxed crossings of a barrier (migration `00109`): who asked (`user_id`), the person
or resource on the other side (`counterpart_json`: `{"type": "user", "id"}`, or
`{"type": "resource", "kind", "id", "owner"}` with the kind `igloo`, `site` or `project`), `reason`, `days` (1 to 30),
`status` (`pending`, `approved`, `rejected`, `revoked`), who decided (`approved_by`),
`decided_at`, `decision_note` and `expires_at`, set on approval.

### `barrier_events`

Each attempt a barrier stopped (migration `00109`): `barrier_id`, `actor_id`,
`other_id`, `purpose` and `created_at`, for the barriers page's last 30 days and the
anomaly rule.

### `barrier_suspensions`

What a barrier cuts off that was shared before it (migration `00570`): the `kind` (`site`,
`project` or `data_source`), `object_id` and `name`, its `owners`, the `people` kept from
it and when it was first found (`found_at`). A report, rebuilt by each scan; access is
refused by the check at each door, never from this table.

## Operations

### `ops_freezes`

Freezes (migration `00203`, spec §15.1, D-324). `scope` is `all`, `groups` or `templates`,
with group or template ids in `targets` (empty for all). `message` and `eta` are shown to
everyone signed in; `reason` is for admins. `starts_at` may be in the future, for a
scheduled freeze. `stop_id` names the emergency stop that left it on. Lifting sets
`lifted_at` and `lifted_by`; rows are kept. Migration `00204` adds the scope `users`, for
the freeze a stop by users or tag leaves on the people it reached.

### `ops_stops` and `ops_stop_items`

Emergency stops (migration `00204`, spec §15.1, D-325). A stop has a `scope` (`all`,
`groups`, `templates`, `users` or `tag`), its `targets`, a `mode` (`save_and_stop`,
`hard_stop` or `network_cut`), a reason, who made it (none from the host tool) and
`finished_at` once every item has an outcome. Each item is one igloo, `pending` until it
is `done`, `failed` (with `error`) or `skipped`.

`igloos.network_cut_at` (same migration) is set while an igloo's network is cut; the
reconciler then keeps the cut firewall in place of the baseline.

`igloos.quarantine_json` holds a quarantine (spec §15.2): `reason`, `by`, `at`, `was`
(the status before), `snapshots` (the forensic save points), `secrets_cleared`,
`problems` and `quota_excluded`. Release clears it with `network_cut_at`; the
`legal_hold` column stays until a second admin approves its removal.

## Learning

### `tutorial_progress`

Each person's place in each tutorial (migration `00119`, spec §29.3, D-253), keyed by
person and tutorial id; tutorials themselves are YAML, built in under `tutorials/`.
`version` is the version being taken, `step` the index of the current step in the full
tutorial, `answers` the quiz answers by step index. `score` is the last quiz score in
percent (quizzes can be retried); `passed_version` and `passed_at` are from the last pass
and are never cleared by a later failed attempt. Starting another version starts the
answers afresh.

### `custom_tutorials`

Tutorials written in Iglu (migration `00124`, spec §29.3, D-262), beside the built-in
library in `tutorials/`. `document` is the tutorial in the built-in YAML format, as JSON,
quiz answers included; `revision` counts saves so an editor working from an old copy is
refused. Each publish is also an object version (`object_versions`, kind `tutorial`).

### `tutorial_images`

Pictures shown in custom tutorial steps (migration `00125`, spec §29.3, D-264). `id` is
the SHA-256 of `data` in hex, so a picture is stored once and keeps its name across
configuration bundles; `content_type` is read from the bytes (PNG, JPEG, GIF or WebP);
`data` is at most 2 MB.

### `setup_progress`

The admin first-run setup wizard (migration `00126`, spec §29.3, D-265): one row for the
install. `steps` maps a step id to what a person recorded: `state` `done` (only for the
steps Iglu cannot check itself) or `skipped`, when, and for `web_zone` the last DNS and
TLS test. Everything else about a step is read from Iglu each time it is asked.

### `onboarding_progress`

Each person's first-run onboarding (migration `00121`, spec §29.1, D-256), one row a
person, made on their first read. `welcome` is `pending`, `done` (took the tour) or
`skipped`; `steps` maps a getting-started step id to when it was first seen done, from the
person's own audit entries; `checklist_dismissed_at` is set when they hide the checklist;
`whats_new_seen` is the newest release whose notes they have seen, set to the newest
release when the row is made. `nudges_off` is the person's own switch for "New to this?"
chips and `nudges_dismissed` the features whose chip they closed (at most 100; migration
`00123`, D-260).

### `training_due`

When a required tutorial someone passed is due again (migration `00122`, spec §29.3,
D-259): set the first time Iglu sees the pass lapse, after a new tutorial version or
`learning.recert_days`, and removed when they pass again.

### `search_index`, `search_recent`, `search_pins`

Global search (migration `00499`, spec §29.2, D-257). `search_index` holds one row per
searchable object, keyed by `(object_type, object_id)`, with the owner, the groups that
scope it, the cost centre, a title, subtitle and keywords, and a stored `tsvector` built
from them (title weighted highest). Triggers on the source tables keep it current; help
sections and settings are written by the server at start. `search_recent` keeps a
person's last 20 opened results and `search_pins` up to 20 pinned ones; both point at
index rows by type and id and are removed with the person.

### Practice igloos (`igloos.practice`, `igloos.practice_tutorial`)

A practice igloo (spec §29.3) is an `igloos` row with `practice` true and the
tutorial it was made for in `practice_tutorial` (both or neither, checked). It
counts against no personal or team quota, takes from the practice pool, is not
backed up, and the reconcile loop deletes it 24 hours after `created_at`. At
most one a person is open at a time.

## Internal

### `first_start_imports`

One row per environment value that Iglu imports once and never again (migration
`00010`). So far only `role_map`, for `ROLE_MAP`.

| Column | Type | Null | Notes |
|---|---|---|---|
| `name` | `text` | no | Primary key. |
| `imported_at` | `timestamptz` | no | Defaults to `now()`. |

### `goose_db_version`

Created and maintained by goose to record which migrations have been applied. Iglu
never writes to it directly.

## Every table

In order of name. Each lists its columns, its primary and foreign keys, and its other
indexes. What the personal data in them is for and how long it is kept is in the
[personal data inventory](privacy.md).

<!-- Generated below: go test ./internal/privacy -run TestEveryTableIsInTheDataModel -update -->

### Table `access_requests`

Requests for more than policy gives.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `user_id` | `uuid` | no |  |
| `field` | `text` | no |  |
| `value` | `jsonb` | no |  |
| `justification` | `text` | no |  |
| `days` | `integer` | no |  |
| `status` | `text` | no | `'pending'::text` |
| `decided_by` | `uuid` | yes |  |
| `decided_at` | `timestamp with time zone` | yes |  |
| `note` | `text` | no | `''::text` |
| `created_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (decided_by) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `access_requests_pending`: `(created_at) WHERE (status = 'pending'::text)`
- Unique index `access_requests_open`: `(user_id, field) WHERE (status = 'pending'::text)`

### Table `access_review_campaigns`

Access review campaigns.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `name` | `text` | no |  |
| `scope_group_ids` | `uuid[]` | yes |  |
| `reviewer_rule` | `text` | no |  |
| `reviewer_ids` | `uuid[]` | no | `'{}'::uuid[]` |
| `cadence` | `text` | no |  |
| `start_at` | `timestamp with time zone` | no |  |
| `due_at` | `timestamp with time zone` | no |  |
| `auto_action_on_no_response` | `text` | no |  |
| `status` | `text` | no | `'scheduled'::text` |
| `previous_id` | `uuid` | yes |  |
| `created_by` | `uuid` | yes |  |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `started_at` | `timestamp with time zone` | yes |  |
| `closed_at` | `timestamp with time zone` | yes |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (previous_id) REFERENCES access_review_campaigns(id) ON DELETE SET NULL`
- Index `access_review_campaigns_status`: `(status, start_at)`
- Unique index `access_review_campaigns_previous_id_key`: `(previous_id)`

### Table `access_review_items`

Access review decisions.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `campaign_id` | `uuid` | no |  |
| `subject_type` | `text` | no |  |
| `subject_id` | `text` | no |  |
| `group_id` | `uuid` | yes |  |
| `user_id` | `uuid` | yes |  |
| `reviewer_id` | `uuid` | yes |  |
| `reviewer_pool` | `text` | no | `''::text` |
| `decision` | `text` | yes |  |
| `reason` | `text` | no | `''::text` |
| `decided_by` | `uuid` | yes |  |
| `decided_at` | `timestamp with time zone` | yes |  |
| `applied_at` | `timestamp with time zone` | yes |  |
| `apply_error` | `text` | no | `''::text` |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (campaign_id) REFERENCES access_review_campaigns(id) ON DELETE CASCADE`
- `FOREIGN KEY (decided_by) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (group_id) REFERENCES groups(id) ON DELETE SET NULL`
- `FOREIGN KEY (reviewer_id) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `access_review_items_reviewer`: `(reviewer_id) WHERE (decision IS NULL)`
- Index `access_review_items_user`: `(user_id)`
- Unique index `access_review_items_subject`: `(campaign_id, subject_type, subject_id, COALESCE((user_id)::text, ''::text))`

### Table `active_hours`

Telling work at unusual hours, only while that anomaly rule is on.

| Column | Type | Null | Default |
|---|---|---|---|
| `user_id` | `uuid` | no |  |
| `hour` | `timestamp with time zone` | no |  |

- `PRIMARY KEY (user_id, hour)`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `active_hours_hour`: `(hour)`

### Table `ado_push_links`

Pushing to Azure DevOps as the person.

| Column | Type | Null | Default |
|---|---|---|---|
| `user_id` | `uuid` | no |  |
| `subject` | `text` | no |  |
| `refresh_token` | `bytea` | no |  |
| `linked_at` | `timestamp with time zone` | no | `now()` |
| `manage` | `boolean` | no | `false` |

- `PRIMARY KEY (user_id)`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`

### Table `agent_rollout_igloos`

How each igloo took a new agent.

| Column | Type | Null | Default |
|---|---|---|---|
| `version` | `text` | no |  |
| `igloo_id` | `uuid` | no |  |
| `from_version` | `text` | no |  |
| `at` | `timestamp with time zone` | no | `now()` |
| `ok` | `boolean` | yes |  |
| `error` | `text` | no | `''::text` |

- `PRIMARY KEY (version, igloo_id)`
- `FOREIGN KEY (igloo_id) REFERENCES igloos(id) ON DELETE CASCADE`
- `FOREIGN KEY (version) REFERENCES agent_rollouts(version) ON DELETE CASCADE`

### Table `agent_rollouts`

Rollouts of new agents.

| Column | Type | Null | Default |
|---|---|---|---|
| `version` | `text` | no |  |
| `stage` | `smallint` | no | `5` |
| `started_at` | `timestamp with time zone` | no | `now()` |
| `started_by` | `uuid` | yes |  |
| `stage_at` | `timestamp with time zone` | no | `now()` |
| `paused_reason` | `text` | no | `''::text` |
| `paused_at` | `timestamp with time zone` | yes |  |
| `completed_at` | `timestamp with time zone` | yes |  |

- `PRIMARY KEY (version)`
- `FOREIGN KEY (started_by) REFERENCES users(id) ON DELETE SET NULL`
- Unique index `agent_rollouts_one`: `((true)) WHERE (completed_at IS NULL)`

### Table `ai_policy_acks`

Proof a person accepted the AI usage policy.

| Column | Type | Null | Default |
|---|---|---|---|
| `user_id` | `uuid` | no |  |
| `provider_id` | `text` | no |  |
| `text` | `text` | no |  |
| `acknowledged_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (user_id, provider_id)`
- `FOREIGN KEY (provider_id) REFERENCES ai_providers(id)`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`

### Table `ai_providers`

The AI assistants an igloo may use, and the hosts each needs.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `text` | no |  |
| `name` | `text` | no |  |
| `description` | `text` | no | `''::text` |
| `egress_domains` | `text[]` | no | `'{}'::text[]` |
| `extension_ids` | `text[]` | no | `'{}'::text[]` |
| `via_gateway` | `boolean` | no | `false` |
| `data_terms_url` | `text` | no | `''::text` |
| `enabled` | `boolean` | no | `true` |
| `version` | `integer` | no | `1` |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `updated_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`
- Unique index `ai_providers_name`: `(lower(name))`

### Table `alerts`

Anomaly alerts.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `rule_id` | `text` | no |  |
| `rule_name` | `text` | no |  |
| `severity` | `text` | no |  |
| `user_id` | `uuid` | yes |  |
| `igloo_id` | `uuid` | yes |  |
| `subject_key` | `text` | no |  |
| `subject_json` | `jsonb` | no |  |
| `evidence_json` | `jsonb` | no |  |
| `evidence_at` | `timestamp with time zone` | no |  |
| `status` | `text` | no | `'open'::text` |
| `status_at` | `timestamp with time zone` | no |  |
| `status_by` | `uuid` | yes |  |
| `assignee_id` | `uuid` | yes |  |
| `count` | `integer` | no | `1` |
| `first_at` | `timestamp with time zone` | no |  |
| `last_at` | `timestamp with time zone` | no |  |
| `resolution_note` | `text` | no | `''::text` |
| `actions_json` | `jsonb` | no | `'[]'::jsonb` |
| `acting_until` | `timestamp with time zone` | yes |  |
| `told_at` | `timestamp with time zone` | yes |  |
| `webhook_due_at` | `timestamp with time zone` | yes |  |
| `webhook_tries` | `integer` | no | `0` |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (assignee_id) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (status_by) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE SET NULL`
- Index `alerts_first`: `(first_at DESC, id DESC)`
- Index `alerts_igloo`: `(igloo_id, first_at)`
- Index `alerts_open`: `(severity) WHERE (status = ANY (ARRAY['open'::text, 'acknowledged'::text]))`
- Index `alerts_subject`: `(rule_id, subject_key, first_at DESC)`
- Index `alerts_to_act`: `(first_at) WHERE ((actions_json @> '[{"status": "pending"}]'::jsonb) OR (actions_json @> '[{"status": "waiting"}]'::jsonb))`
- Index `alerts_untold`: `(first_at) WHERE (told_at IS NULL)`
- Index `alerts_user`: `(user_id)`
- Index `alerts_webhook`: `(webhook_due_at) WHERE (webhook_due_at IS NOT NULL)`

### Table `anomaly_rules`

The rules that raise alerts.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `text` | no |  |
| `name` | `text` | no |  |
| `description` | `text` | no | `''::text` |
| `signal` | `text` | no |  |
| `condition_json` | `jsonb` | no | `'{}'::jsonb` |
| `window_minutes` | `integer` | no |  |
| `threshold` | `double precision` | no |  |
| `severity` | `text` | no |  |
| `scope_group_ids` | `uuid[]` | no | `'{}'::uuid[]` |
| `exempt_group_ids` | `uuid[]` | no | `'{}'::uuid[]` |
| `actions` | `text[]` | no | `'{alert}'::text[]` |
| `cooldown_minutes` | `integer` | no |  |
| `enabled` | `boolean` | no | `true` |
| `builtin` | `boolean` | no | `false` |
| `version` | `integer` | no | `1` |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `updated_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`
- Unique index `anomaly_rules_name`: `(lower(name))`

### Table `assistant_codes`

Connecting an AI assistant in the browser.

| Column | Type | Null | Default |
|---|---|---|---|
| `code_hash` | `bytea` | no |  |
| `user_id` | `uuid` | no |  |
| `scopes` | `text[]` | no |  |
| `client_hash` | `bytea` | no |  |
| `name` | `text` | no |  |
| `redirect_uri` | `text` | no |  |
| `challenge` | `text` | no |  |
| `auth_provider` | `text` | no |  |
| `authenticated_at` | `timestamp with time zone` | yes |  |
| `expires_at` | `timestamp with time zone` | no |  |

- `PRIMARY KEY (code_hash)`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `assistant_codes_expires_at`: `(expires_at)`

### Table `audit_events`

The audit log.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `bigint` | no |  |
| `ts` | `timestamp with time zone` | no |  |
| `actor_user_id` | `uuid` | yes |  |
| `actor_display_enc` | `bytea` | yes |  |
| `actor_upn_hmac` | `bytea` | yes |  |
| `actor_roles` | `text[]` | no | `'{}'::text[]` |
| `auth_provider` | `text` | no | `''::text` |
| `session_id` | `text` | no | `''::text` |
| `action` | `text` | no |  |
| `target_type` | `text` | no | `''::text` |
| `target_id` | `text` | no | `''::text` |
| `outcome` | `text` | no |  |
| `ip_enc` | `bytea` | yes |  |
| `user_agent_enc` | `bytea` | yes |  |
| `request_id` | `text` | no | `''::text` |
| `details_json` | `jsonb` | no | `'{}'::jsonb` |
| `prev_hash` | `bytea` | no |  |
| `hash` | `bytea` | no |  |

- `PRIMARY KEY (id)`
- Index `audit_events_action`: `(action text_pattern_ops, ts)`
- Index `audit_events_actor`: `(actor_user_id, ts)`
- Index `audit_events_target`: `(target_type, target_id, ts)`
- Index `audit_events_ts`: `(ts)`
- Unique index `audit_events_hash_key`: `(hash)`

### Table `barrier_crossings`

Approved crossings of information barriers.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `barrier_id` | `uuid` | no |  |
| `user_id` | `uuid` | no |  |
| `counterpart_json` | `jsonb` | no |  |
| `reason` | `text` | no |  |
| `status` | `text` | no | `'pending'::text` |
| `days` | `integer` | no |  |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `approved_by` | `uuid` | yes |  |
| `decided_at` | `timestamp with time zone` | yes |  |
| `decision_note` | `text` | no | `''::text` |
| `expires_at` | `timestamp with time zone` | yes |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (approved_by) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (barrier_id) REFERENCES barriers(id) ON DELETE CASCADE`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `barrier_crossings_user`: `(user_id, status)`

### Table `barrier_events`

Crossings and blocked attempts.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `bigint` | no | `nextval('barrier_events_id_seq'::regclass)` |
| `barrier_id` | `uuid` | yes |  |
| `actor_id` | `uuid` | yes |  |
| `other_id` | `uuid` | yes |  |
| `purpose` | `text` | no |  |
| `created_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (actor_id) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (barrier_id) REFERENCES barriers(id) ON DELETE SET NULL`
- `FOREIGN KEY (other_id) REFERENCES users(id) ON DELETE SET NULL`
- Index `barrier_events_actor`: `(actor_id, created_at)`
- Index `barrier_events_at`: `(created_at)`

### Table `barrier_sides`

The groups on each side of an information barrier.

| Column | Type | Null | Default |
|---|---|---|---|
| `barrier_id` | `uuid` | no |  |
| `side` | `text` | no |  |
| `group_id` | `uuid` | no |  |

- `PRIMARY KEY (barrier_id, group_id)`
- `FOREIGN KEY (barrier_id) REFERENCES barriers(id) ON DELETE CASCADE`
- `FOREIGN KEY (group_id) REFERENCES groups(id) ON DELETE RESTRICT`
- Index `barrier_sides_group`: `(group_id)`

### Table `barrier_suspensions`

What a barrier cuts off that was shared before.

| Column | Type | Null | Default |
|---|---|---|---|
| `barrier_id` | `uuid` | no |  |
| `kind` | `text` | no |  |
| `object_id` | `uuid` | no |  |
| `name` | `text` | no |  |
| `owners` | `uuid[]` | no |  |
| `people` | `uuid[]` | no |  |
| `found_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (barrier_id, kind, object_id)`
- `FOREIGN KEY (barrier_id) REFERENCES barriers(id) ON DELETE CASCADE`

### Table `barriers`

Information barriers.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `name` | `text` | no |  |
| `description` | `text` | no | `''::text` |
| `mode` | `text` | no |  |
| `owner_id` | `uuid` | yes |  |
| `enabled` | `boolean` | no | `true` |
| `version` | `integer` | no | `1` |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `updated_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (owner_id) REFERENCES users(id) ON DELETE SET NULL`
- Unique index `barriers_name`: `(lower(name))`

### Table `baselines`

Telling an unusual amount from a usual one.

| Column | Type | Null | Default |
|---|---|---|---|
| `signal` | `text` | no |  |
| `subject` | `text` | no |  |
| `p95` | `double precision` | no |  |
| `days` | `integer` | no |  |
| `computed_at` | `timestamp with time zone` | no |  |

- `PRIMARY KEY (signal, subject)`

### Table `branch_protection_profiles`

What a new repository's default branch asks for.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `text` | no |  |
| `name` | `text` | no |  |
| `description` | `text` | no | `''::text` |
| `require_pull_requests` | `boolean` | no | `true` |
| `min_reviewers` | `integer` | no | `1` |
| `block_force_push` | `boolean` | no | `true` |
| `required_checks` | `text[]` | no | `'{}'::text[]` |
| `version` | `integer` | no | `1` |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `updated_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`
- Unique index `branch_protection_profiles_name`: `(lower(name))`

### Table `break_glass`

The emergency account.

| Column | Type | Null | Default |
|---|---|---|---|
| `only_row` | `boolean` | no | `true` |
| `user_id` | `uuid` | no |  |
| `totp_secret_enc` | `bytea` | no |  |
| `password_hash` | `bytea` | yes |  |
| `enabled_until` | `timestamp with time zone` | yes |  |
| `last_step` | `bigint` | no | `0` |

- `PRIMARY KEY (only_row)`
- `FOREIGN KEY (user_id) REFERENCES users(id)`
- Unique index `break_glass_user_id_key`: `(user_id)`

### Table `budget_events`

The budget alerts each month has already sent.

| Column | Type | Null | Default |
|---|---|---|---|
| `group_id` | `uuid` | no |  |
| `month` | `text` | no |  |
| `threshold` | `integer` | no |  |
| `spent` | `double precision` | no |  |
| `budget` | `double precision` | no |  |
| `at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (group_id, month, threshold)`
- `FOREIGN KEY (group_id) REFERENCES groups(id) ON DELETE CASCADE`

### Table `budget_topups`

Asks for more budget.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `uuidv7()` |
| `group_id` | `uuid` | no |  |
| `month` | `text` | no |  |
| `amount` | `double precision` | no |  |
| `reason` | `text` | no |  |
| `status` | `text` | no | `'pending'::text` |
| `requested_by` | `uuid` | yes |  |
| `requested_at` | `timestamp with time zone` | no | `now()` |
| `decided_by` | `uuid` | yes |  |
| `decided_at` | `timestamp with time zone` | yes |  |
| `note` | `text` | no | `''::text` |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (decided_by) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (group_id) REFERENCES groups(id) ON DELETE CASCADE`
- `FOREIGN KEY (requested_by) REFERENCES users(id) ON DELETE SET NULL`
- Index `budget_topups_group`: `(group_id, month)`
- Unique index `budget_topups_pending`: `(group_id, month) WHERE (status = 'pending'::text)`

### Table `ca_bundles`

Certificate authorities igloos and package tools trust.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `text` | no |  |
| `name` | `text` | no |  |
| `pem` | `text` | no |  |
| `notes` | `text` | no | `''::text` |
| `version` | `integer` | no | `1` |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `updated_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`
- Unique index `ca_bundles_name`: `(lower(name))`

### Table `capacity_nodes`

The last reading of each Proxmox node.

| Column | Type | Null | Default |
|---|---|---|---|
| `node` | `text` | no |  |
| `online` | `boolean` | no |  |
| `cores` | `integer` | no |  |
| `memory_mb` | `bigint` | no |  |
| `storage_gb` | `bigint` | no |  |
| `storage_used_gb` | `bigint` | no |  |
| `sampled_at` | `timestamp with time zone` | no |  |
| `state` | `text` | no | `'active'::text` |
| `state_reason` | `text` | no | `''::text` |
| `state_at` | `timestamp with time zone` | yes |  |
| `labels` | `text[]` | no | `'{}'::text[]` |
| `gpus` | `integer` | no | `0` |
| `storage_ids` | `text[]` | no | `'{}'::text[]` |
| `shared_storage_ids` | `text[]` | no | `'{}'::text[]` |
| `template_vmids` | `integer[]` | no | `'{}'::integer[]` |
| `last_seen` | `timestamp with time zone` | yes |  |
| `drain_at` | `timestamp with time zone` | yes |  |
| `drain_note` | `text` | no | `''::text` |
| `recover_at` | `timestamp with time zone` | yes |  |
| `hostd_version` | `text` | no | `''::text` |
| `hostd_error` | `text` | no | `''::text` |

- `PRIMARY KEY (node)`

### Table `capacity_samples`

How full the nodes were over time.

| Column | Type | Null | Default |
|---|---|---|---|
| `at` | `timestamp with time zone` | no |  |
| `hourly` | `boolean` | no | `false` |
| `cores` | `integer` | no |  |
| `cores_committed` | `integer` | no |  |
| `cores_used` | `real` | no |  |
| `memory_mb` | `bigint` | no |  |
| `memory_committed_mb` | `bigint` | no |  |
| `memory_used_mb` | `bigint` | no |  |
| `disk_gb` | `bigint` | no |  |
| `disk_committed_gb` | `bigint` | no |  |
| `disk_used_gb` | `bigint` | no |  |
| `running_igloos` | `integer` | no |  |

- `PRIMARY KEY (hourly, at)`
- Index `capacity_samples_at`: `(at)`

### Table `change_approval_state`

When change approval was last switched on or off.

| Column | Type | Null | Default |
|---|---|---|---|
| `one` | `boolean` | no | `true` |
| `bootstrap_ended_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (one)`

### Table `change_requests`

Change approval.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `author_id` | `uuid` | yes |  |
| `author_provider` | `text` | no |  |
| `kind` | `text` | no |  |
| `target_id` | `text` | no | `''::text` |
| `operation` | `text` | no |  |
| `method` | `text` | no |  |
| `path` | `text` | no |  |
| `body` | `jsonb` | yes |  |
| `before_json` | `jsonb` | yes |  |
| `after_json` | `jsonb` | yes |  |
| `reason` | `text` | no | `''::text` |
| `impact_json` | `jsonb` | yes |  |
| `status` | `text` | no |  |
| `mode` | `text` | no | `'four_eyes'::text` |
| `stale_reason` | `text` | no | `''::text` |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `expires_at` | `timestamp with time zone` | no |  |
| `decided_by` | `uuid` | yes |  |
| `decided_at` | `timestamp with time zone` | yes |  |
| `decision_comment` | `text` | no | `''::text` |
| `applied_at` | `timestamp with time zone` | yes |  |
| `reviewed_by` | `uuid` | yes |  |
| `reviewed_at` | `timestamp with time zone` | yes |  |
| `review_comment` | `text` | no | `''::text` |
| `ticket_ref` | `text` | no | `''::text` |
| `git_commit` | `text` | no | `''::text` |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (author_id) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (decided_by) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (reviewed_by) REFERENCES users(id) ON DELETE SET NULL`
- Index `change_requests_author`: `(author_id, created_at DESC)`
- Index `change_requests_for_git`: `(applied_at) WHERE ((status = 'applied'::text) AND (git_commit = ''::text))`
- Index `change_requests_queue`: `(status, created_at DESC)`
- Index `change_requests_target`: `(kind, target_id) WHERE (status = 'pending'::text)`
- Index `change_requests_unreviewed`: `(applied_at) WHERE ((status = 'applied'::text) AND (mode = ANY (ARRAY['emergency'::text, 'bootstrap'::text])) AND (reviewed_at IS NULL))`

### Table `cli_tokens`

Machines signed in with the iglu command, and connected AI assistants.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `user_id` | `uuid` | no |  |
| `scopes` | `text[]` | no |  |
| `token_hash` | `bytea` | no |  |
| `token_expires_at` | `timestamp with time zone` | no |  |
| `refresh_hash` | `bytea` | yes |  |
| `spent_refresh_hash` | `bytea` | yes |  |
| `machine` | `text` | no |  |
| `os` | `text` | no |  |
| `client_version` | `text` | no |  |
| `ip` | `inet` | yes |  |
| `created_at` | `timestamp with time zone` | no |  |
| `last_used_at` | `timestamp with time zone` | no |  |
| `expires_at` | `timestamp with time zone` | no |  |
| `revoked_at` | `timestamp with time zone` | yes |  |
| `kind` | `text` | no | `'command'::text` |
| `client_hash` | `bytea` | yes |  |
| `auth_provider` | `text` | no | `''::text` |
| `authenticated_at` | `timestamp with time zone` | yes |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `cli_tokens_user_id`: `(user_id)`
- Unique index `cli_tokens_refresh_hash_key`: `(refresh_hash)`
- Unique index `cli_tokens_spent_refresh_hash_key`: `(spent_refresh_hash)`
- Unique index `cli_tokens_token_hash_key`: `(token_hash)`

### Table `code_quality_blocks`

Code-quality hook blocks.

| Column | Type | Null | Default |
|---|---|---|---|
| `igloo_id` | `uuid` | no |  |
| `owner_id` | `uuid` | no |  |
| `day` | `date` | no |  |
| `blocks` | `integer` | no |  |

- `PRIMARY KEY (igloo_id, day)`
- `FOREIGN KEY (owner_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `code_quality_blocks_day`: `(day)`

### Table `code_quality_profiles`

The checks run on each commit.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `text` | no |  |
| `name` | `text` | no |  |
| `description` | `text` | no | `''::text` |
| `hooks` | `text[]` | no | `'{}'::text[]` |
| `max_file_kb` | `integer` | no | `5120` |
| `ruff_toml` | `text` | no | `''::text` |
| `prettierrc` | `text` | no | `'{}'::text` |
| `version` | `integer` | no | `1` |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `updated_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`
- Unique index `code_quality_profiles_name`: `(lower(name))`

### Table `collab_participants`

Who works or watches in whose igloo now.

| Column | Type | Null | Default |
|---|---|---|---|
| `session_id` | `uuid` | no |  |
| `user_id` | `uuid` | no |  |
| `role` | `text` | no |  |
| `invited_at` | `timestamp with time zone` | no |  |
| `ends_at` | `timestamp with time zone` | no |  |
| `joined_at` | `timestamp with time zone` | yes |  |
| `seen_at` | `timestamp with time zone` | yes |  |

- `PRIMARY KEY (session_id, user_id)`
- `FOREIGN KEY (session_id) REFERENCES collab_sessions(id) ON DELETE CASCADE`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `collab_participants_user`: `(user_id)`

### Table `collab_requests`

Invitations to someone outside the owner's groups, which can need approval.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `igloo_id` | `uuid` | no |  |
| `requester_id` | `uuid` | no |  |
| `user_id` | `uuid` | no |  |
| `role` | `text` | no |  |
| `minutes` | `integer` | no |  |
| `reason` | `text` | no | `''::text` |
| `status` | `text` | no |  |
| `created_at` | `timestamp with time zone` | no |  |
| `decided_at` | `timestamp with time zone` | yes |  |
| `decided_by` | `uuid` | yes |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (decided_by) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (igloo_id) REFERENCES igloos(id) ON DELETE CASCADE`
- `FOREIGN KEY (requester_id) REFERENCES users(id) ON DELETE CASCADE`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `collab_requests_people`: `(requester_id, user_id)`
- Unique index `collab_requests_pending`: `(igloo_id, user_id) WHERE (status = 'pending'::text)`

### Table `collab_sessions`

Igloos that others work or watch in now.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `igloo_id` | `uuid` | no |  |
| `started_at` | `timestamp with time zone` | no |  |
| `ends_at` | `timestamp with time zone` | no |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (igloo_id) REFERENCES igloos(id) ON DELETE CASCADE`
- Unique index `collab_sessions_igloo_id_key`: `(igloo_id)`

### Table `command_events`

Command audit, where a policy or the igloo's owner turned it on; read only by command auditors, each read audited.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no |  |
| `igloo_id` | `uuid` | no |  |
| `igloo_name` | `text` | no |  |
| `user_id` | `uuid` | no |  |
| `at` | `timestamp with time zone` | no |  |
| `received_at` | `timestamp with time zone` | no |  |
| `tty` | `text` | no |  |
| `cwd` | `text` | no |  |
| `exit_code` | `smallint` | no |  |
| `command` | `text` | no |  |
| `session_user_id` | `uuid` | yes |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (session_user_id) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `command_events_igloo`: `(igloo_id, at DESC, id DESC)`
- Index `command_events_igloo_received`: `(igloo_id, received_at)`
- Index `command_events_received`: `(received_at)`
- Index `command_events_session_user`: `(session_user_id, at DESC, id DESC) WHERE (session_user_id IS NOT NULL)`
- Index `command_events_user`: `(user_id, at DESC, id DESC)`

### Table `command_export_requests`

Requests to include typed commands in an export of a person's data.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `subject_id` | `uuid` | no |  |
| `requested_by` | `uuid` | no |  |
| `reason` | `text` | no |  |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `decided_by` | `uuid` | yes |  |
| `decided_at` | `timestamp with time zone` | yes |  |
| `approved` | `boolean` | yes |  |
| `comment` | `text` | no | `''::text` |
| `used_at` | `timestamp with time zone` | yes |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (decided_by) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (requested_by) REFERENCES users(id) ON DELETE CASCADE`
- `FOREIGN KEY (subject_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `command_export_requests_newest`: `(created_at DESC)`
- Unique index `command_export_requests_open`: `(subject_id, requested_by) WHERE (decided_at IS NULL)`

### Table `config_exports`

Configuration exports.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `selection_json` | `jsonb` | no |  |
| `scope_json` | `jsonb` | no |  |
| `sha256` | `text` | no |  |
| `created_by` | `uuid` | yes |  |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `path` | `text` | no | `''::text` |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL`
- Index `config_exports_created_at`: `(created_at DESC)`

### Table `config_git`

The state of the configuration repository.

| Column | Type | Null | Default |
|---|---|---|---|
| `one` | `boolean` | no | `true` |
| `repo` | `text` | no | `''::text` |
| `branch` | `text` | no | `''::text` |
| `commit_sha` | `text` | no | `''::text` |
| `committed_at` | `timestamp with time zone` | yes |  |
| `agreed_json` | `jsonb` | no | `'{}'::jsonb` |
| `drift_json` | `jsonb` | no | `'[]'::jsonb` |
| `problem` | `text` | no | `''::text` |
| `checked_at` | `timestamp with time zone` | yes |  |

- `PRIMARY KEY (one)`

### Table `config_imports`

Configuration imports.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `bundle` | `bytea` | no |  |
| `manifest_json` | `jsonb` | no |  |
| `diff_json` | `jsonb` | no |  |
| `mapping_json` | `jsonb` | no | `'{}'::jsonb` |
| `change_request_id` | `uuid` | yes |  |
| `status` | `text` | no | `'validated'::text` |
| `created_by` | `uuid` | yes |  |
| `created_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (change_request_id) REFERENCES change_requests(id) ON DELETE SET NULL`
- `FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL`
- Index `config_imports_created_at`: `(created_at DESC)`

### Table `config_signing_keys`

The public keys that sign configuration bundles.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `text` | no |  |
| `public_key` | `bytea` | no |  |
| `private_key_sealed` | `bytea` | no |  |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `retired_at` | `timestamp with time zone` | yes |  |

- `PRIMARY KEY (id)`
- Unique index `config_signing_keys_current`: `((true)) WHERE (retired_at IS NULL)`

### Table `console_lines`

The newest lines of every server's logs, for the live console, only while two or more servers run.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `bigint` | no |  |
| `source` | `text` | no |  |
| `line` | `text` | no |  |

- `PRIMARY KEY (id)`
- Index `console_lines_source`: `(source, id)`

### Table `custom_tutorials`

Tutorials admins wrote.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `text` | no |  |
| `document` | `jsonb` | no |  |
| `revision` | `integer` | no | `1` |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `updated_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`

### Table `data_access_grants`

Data access grants.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `user_id` | `uuid` | no |  |
| `source_id` | `uuid` | no |  |
| `mode` | `text` | no |  |
| `auth_mode` | `text` | no |  |
| `subpaths` | `text[]` | no | `'{}'::text[]` |
| `approved_by` | `uuid[]` | no | `'{}'::uuid[]` |
| `approved_at` | `timestamp with time zone` | no | `now()` |
| `expires_at` | `timestamp with time zone` | no |  |
| `request_id` | `uuid` | yes |  |
| `rule_ref` | `jsonb` | yes |  |
| `revoked_at` | `timestamp with time zone` | yes |  |
| `revoked_by` | `uuid` | yes |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (request_id) REFERENCES data_access_requests(id) ON DELETE SET NULL`
- `FOREIGN KEY (revoked_by) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (source_id) REFERENCES data_sources(id) ON DELETE CASCADE`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `data_access_grants_user`: `(user_id, source_id) WHERE (revoked_at IS NULL)`
- Unique index `data_access_grants_request_id_key`: `(request_id)`

### Table `data_access_requests`

Data access requests.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `user_id` | `uuid` | no |  |
| `source_id` | `uuid` | no |  |
| `mode` | `text` | no |  |
| `auth_mode` | `text` | no |  |
| `subpaths` | `text[]` | no | `'{}'::text[]` |
| `justification` | `text` | no |  |
| `days` | `integer` | no |  |
| `igloo_ids` | `uuid[]` | no | `'{}'::uuid[]` |
| `approval` | `text` | no |  |
| `manager_id` | `uuid` | yes |  |
| `rule_ref` | `jsonb` | no |  |
| `status` | `text` | no | `'pending'::text` |
| `owner_decided_by` | `uuid` | yes |  |
| `manager_decided_by` | `uuid` | yes |  |
| `decided_at` | `timestamp with time zone` | yes |  |
| `note` | `text` | no | `''::text` |
| `created_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (manager_decided_by) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (manager_id) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (owner_decided_by) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (source_id) REFERENCES data_sources(id) ON DELETE CASCADE`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `data_access_requests_source`: `(source_id) WHERE (status = 'pending'::text)`
- Unique index `data_access_requests_open`: `(user_id, source_id) WHERE (status = 'pending'::text)`

### Table `data_attachments`

Data sources attached to igloos.

| Column | Type | Null | Default |
|---|---|---|---|
| `igloo_id` | `uuid` | no |  |
| `source_id` | `uuid` | no |  |
| `mode` | `text` | no |  |
| `auth_mode` | `text` | no |  |
| `grant_id` | `uuid` | yes |  |
| `rule_ref` | `jsonb` | yes |  |
| `status` | `text` | no | `'attached'::text` |
| `status_reason` | `text` | no | `''::text` |
| `attached_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (igloo_id, source_id)`
- `FOREIGN KEY (grant_id) REFERENCES data_access_grants(id) ON DELETE SET NULL`
- `FOREIGN KEY (igloo_id) REFERENCES igloos(id) ON DELETE CASCADE`
- `FOREIGN KEY (source_id) REFERENCES data_sources(id) ON DELETE CASCADE`
- Index `data_attachments_source`: `(source_id)`

### Table `data_credential_issues`

Data credentials issued.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `bigint` | no |  |
| `igloo_id` | `uuid` | no |  |
| `source_id` | `uuid` | no |  |
| `user_id` | `uuid` | no |  |
| `auth_mode` | `text` | no |  |
| `purpose` | `text` | no |  |
| `issued_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (igloo_id) REFERENCES igloos(id) ON DELETE CASCADE`
- `FOREIGN KEY (source_id) REFERENCES data_sources(id) ON DELETE CASCADE`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `data_credential_issues_at`: `(issued_at)`
- Index `data_credential_issues_igloo`: `(igloo_id, issued_at)`
- Index `data_credential_issues_issued`: `(issued_at)`
- Index `data_credential_issues_source`: `(source_id, user_id, issued_at)`

### Table `data_credentials`

A person's own data source sign-in.

| Column | Type | Null | Default |
|---|---|---|---|
| `user_id` | `uuid` | no |  |
| `source_id` | `uuid` | no |  |
| `username` | `text` | no |  |
| `secret_enc` | `bytea` | no |  |
| `updated_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (user_id, source_id)`
- `FOREIGN KEY (source_id) REFERENCES data_sources(id) ON DELETE CASCADE`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`

### Table `data_flow_reads`

Counting data traffic once: the gateway counters as last read.

| Column | Type | Null | Default |
|---|---|---|---|
| `node` | `text` | no |  |
| `igloo_ip` | `inet` | no |  |
| `target_ip` | `inet` | no |  |
| `port` | `integer` | no |  |
| `connections` | `bigint` | no |  |
| `bytes_up` | `bigint` | no |  |
| `bytes_down` | `bigint` | no |  |

- `PRIMARY KEY (node, igloo_ip, target_ip, port)`

### Table `data_session_credentials`

A data source sign-in kept for one session only.

| Column | Type | Null | Default |
|---|---|---|---|
| `user_id` | `uuid` | no |  |
| `source_id` | `uuid` | no |  |
| `session_hash` | `bytea` | no |  |
| `username` | `text` | no |  |
| `secret_enc` | `bytea` | no |  |
| `updated_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (user_id, source_id)`
- `FOREIGN KEY (session_hash) REFERENCES sessions(id_hash) ON UPDATE CASCADE ON DELETE CASCADE`
- `FOREIGN KEY (source_id) REFERENCES data_sources(id) ON DELETE CASCADE`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `data_session_credentials_session`: `(session_hash)`

### Table `data_sources`

The data source catalogue.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `slug` | `text` | no |  |
| `name` | `text` | no |  |
| `description` | `text` | no | `''::text` |
| `type` | `text` | no |  |
| `owner_user_ids` | `uuid[]` | no | `'{}'::uuid[]` |
| `steward_group_id` | `uuid` | yes |  |
| `environment` | `text` | no |  |
| `classification` | `text` | no |  |
| `config_json` | `jsonb` | no | `'{}'::jsonb` |
| `auth_modes_allowed` | `text[]` | no |  |
| `secret_refs_json` | `jsonb` | no | `'{}'::jsonb` |
| `discoverable` | `boolean` | no |  |
| `barrier_side` | `text` | no | `''::text` |
| `tags` | `text[]` | no | `'{}'::text[]` |
| `docs_url` | `text` | no | `''::text` |
| `review_due_at` | `timestamp with time zone` | yes |  |
| `owner_can_grant_directly` | `boolean` | no | `false` |
| `enabled` | `boolean` | no | `true` |
| `version` | `integer` | no | `1` |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `updated_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (steward_group_id) REFERENCES groups(id) ON DELETE SET NULL`
- Index (gin) `data_sources_tags`: `(tags)`
- Unique index `data_sources_name`: `(lower(name))`
- Unique index `data_sources_slug_key`: `(slug)`

### Table `data_usage`

Data source usage.

| Column | Type | Null | Default |
|---|---|---|---|
| `igloo_id` | `uuid` | no |  |
| `user_id` | `uuid` | no |  |
| `source_id` | `uuid` | no |  |
| `hour` | `timestamp with time zone` | no |  |
| `connections` | `bigint` | no | `0` |
| `bytes_up` | `bigint` | no | `0` |
| `bytes_down` | `bigint` | no | `0` |
| `updated_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (igloo_id, source_id, hour)`
- `FOREIGN KEY (source_id) REFERENCES data_sources(id) ON DELETE CASCADE`
- Index `data_usage_hour`: `(hour)`
- Index `data_usage_source_hour`: `(source_id, hour)`

### Table `desktop_files_gone`

Files of desktop recordings to delete, because their record was.

| Column | Type | Null | Default |
|---|---|---|---|
| `file` | `text` | no |  |
| `since` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (file)`

### Table `desktop_sessions`

Session recording of Windows desktops, where a policy or the igloo's owner turned it on; seen only by command auditors, each viewing audited.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no |  |
| `igloo_id` | `uuid` | no |  |
| `igloo_name` | `text` | no |  |
| `owner_id` | `uuid` | no |  |
| `user_id` | `uuid` | no |  |
| `started_at` | `timestamp with time zone` | no |  |
| `ended_at` | `timestamp with time zone` | yes |  |
| `bytes` | `bigint` | no | `0` |
| `file` | `text` | no |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (owner_id) REFERENCES users(id) ON DELETE CASCADE`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `desktop_sessions_igloo`: `(igloo_id, started_at DESC)`
- Index `desktop_sessions_owner`: `(owner_id, started_at DESC)`
- Index `desktop_sessions_started`: `(started_at DESC)`
- Index `desktop_sessions_user`: `(user_id)`

### Table `device_codes`

Sign-ins of the iglu command waiting for a person.

| Column | Type | Null | Default |
|---|---|---|---|
| `device_hash` | `bytea` | no |  |
| `user_code` | `text` | no |  |
| `scopes` | `text[]` | no |  |
| `machine` | `text` | no |  |
| `os` | `text` | no |  |
| `client_version` | `text` | no |  |
| `ip` | `inet` | yes |  |
| `created_at` | `timestamp with time zone` | no |  |
| `expires_at` | `timestamp with time zone` | no |  |
| `poll_seconds` | `integer` | no | `5` |
| `last_polled_at` | `timestamp with time zone` | yes |  |
| `user_id` | `uuid` | yes |  |
| `approved` | `boolean` | yes |  |

- `PRIMARY KEY (device_hash)`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `device_codes_expires_at`: `(expires_at)`
- Unique index `device_codes_user_code_key`: `(user_code)`

### Table `dlp_patterns`

Patterns the download check looks for.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `text` | no |  |
| `name` | `text` | no |  |
| `description` | `text` | no | `''::text` |
| `regex` | `text` | no |  |
| `version` | `integer` | no | `1` |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `updated_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`
- Unique index `dlp_patterns_name`: `(lower(name))`

### Table `download_approvers`

Who may decide a download request.

| Column | Type | Null | Default |
|---|---|---|---|
| `request_id` | `uuid` | no |  |
| `user_id` | `uuid` | no |  |

- `PRIMARY KEY (request_id, user_id)`
- `FOREIGN KEY (request_id) REFERENCES download_requests(id) ON DELETE CASCADE`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `download_approvers_user`: `(user_id)`

### Table `download_decisions`

Download decisions.

| Column | Type | Null | Default |
|---|---|---|---|
| `request_id` | `uuid` | no |  |
| `approver_id` | `uuid` | no |  |
| `approve` | `boolean` | no |  |
| `comment` | `text` | no | `''::text` |
| `decided_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (request_id, approver_id)`
- `FOREIGN KEY (approver_id) REFERENCES users(id) ON DELETE CASCADE`
- `FOREIGN KEY (request_id) REFERENCES download_requests(id) ON DELETE CASCADE`

### Table `download_requests`

Download requests.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `igloo_id` | `uuid` | no |  |
| `igloo_name` | `text` | no |  |
| `requester_id` | `uuid` | no |  |
| `justification` | `text` | no | `''::text` |
| `status` | `text` | no | `'pending'::text` |
| `files` | `jsonb` | no |  |
| `total_bytes` | `bigint` | no |  |
| `checks` | `jsonb` | no | `'{}'::jsonb` |
| `rules` | `jsonb` | no |  |
| `group_ids` | `uuid[]` | no | `'{}'::uuid[]` |
| `approvals_needed` | `integer` | no | `1` |
| `auto_approved` | `boolean` | no | `false` |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `expires_at` | `timestamp with time zone` | no |  |
| `decided_at` | `timestamp with time zone` | yes |  |
| `link_expires_at` | `timestamp with time zone` | yes |  |
| `uses_left` | `integer` | yes |  |
| `staged` | `boolean` | no | `true` |
| `site_id` | `uuid` | yes |  |
| `site_name` | `text` | no | `''::text` |
| `file_count` | `integer` | no | `generated: jsonb_array_length(files)` |
| `kind` | `text` | no | `'files'::text` |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (requester_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `download_requests_created`: `(created_at)`
- Index `download_requests_requester`: `(requester_id, created_at DESC)`
- Index `download_requests_site`: `(site_id) WHERE (site_id IS NOT NULL)`
- Index `download_requests_staged`: `(status) WHERE staged`

### Table `egress_decisions`

The connection log for security investigations.

| Column | Type | Null | Default |
|---|---|---|---|
| `igloo_id` | `uuid` | no |  |
| `user_id` | `uuid` | no |  |
| `host` | `text` | no |  |
| `port` | `integer` | no |  |
| `reason` | `text` | no |  |
| `minute` | `timestamp with time zone` | no |  |
| `count` | `bigint` | no |  |

- `PRIMARY KEY (igloo_id, host, port, reason, minute)`
- Index `egress_decisions_minute`: `(minute)`

### Table `egress_sets`

Egress allow lists.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `text` | no |  |
| `name` | `text` | no |  |
| `description` | `text` | no | `''::text` |
| `domains` | `text[]` | no | `'{}'::text[]` |
| `owner_id` | `uuid` | yes |  |
| `review_due_at` | `date` | no |  |
| `version` | `integer` | no | `1` |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `updated_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (owner_id) REFERENCES users(id) ON DELETE SET NULL`
- Unique index `egress_sets_name`: `(lower(name))`

### Table `egress_usage`

Metering and AI usage.

| Column | Type | Null | Default |
|---|---|---|---|
| `igloo_id` | `uuid` | no |  |
| `user_id` | `uuid` | no |  |
| `host` | `text` | no |  |
| `minute` | `timestamp with time zone` | no |  |
| `connections` | `bigint` | no | `0` |
| `bytes_up` | `bigint` | no | `0` |
| `bytes_down` | `bigint` | no | `0` |

- `PRIMARY KEY (igloo_id, host, minute)`
- Index `egress_usage_minute`: `(minute)`

### Table `egress_usage_hours`

Metering and AI usage.

| Column | Type | Null | Default |
|---|---|---|---|
| `igloo_id` | `uuid` | no |  |
| `user_id` | `uuid` | no |  |
| `host` | `text` | no | `''::text` |
| `hour` | `timestamp with time zone` | no |  |
| `connections` | `bigint` | no | `0` |
| `bytes_up` | `bigint` | no | `0` |
| `bytes_down` | `bigint` | no | `0` |

- `PRIMARY KEY (igloo_id, user_id, host, hour)`
- Index `egress_usage_hours_hour`: `(hour)`

### Table `external_groups`

Which groups each sign-in account is in, as its provider says.

| Column | Type | Null | Default |
|---|---|---|---|
| `provider` | `text` | no |  |
| `subject` | `text` | no |  |
| `group_id` | `text` | no |  |
| `name` | `text` | no |  |

- `PRIMARY KEY (provider, subject, group_id)`
- `FOREIGN KEY (provider, subject) REFERENCES identities(provider, subject) ON DELETE CASCADE`
- Index `external_groups_group`: `(provider, group_id)`

### Table `feature_flags`

Which features are on for each release channel.

| Column | Type | Null | Default |
|---|---|---|---|
| `key` | `text` | no |  |
| `channel_states_json` | `jsonb` | no |  |
| `updated_by` | `uuid` | yes |  |
| `updated_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (key)`
- `FOREIGN KEY (updated_by) REFERENCES users(id) ON DELETE SET NULL`

### Table `first_start_imports`

Environment values imported once.

| Column | Type | Null | Default |
|---|---|---|---|
| `name` | `text` | no |  |
| `imported_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (name)`

### Table `git_credential_issues`

Git credentials issued.

| Column | Type | Null | Default |
|---|---|---|---|
| `igloo_id` | `uuid` | no |  |
| `issued_at` | `timestamp with time zone` | no | `now()` |

- `FOREIGN KEY (igloo_id) REFERENCES igloos(id) ON DELETE CASCADE`
- Index `git_credential_issues_at`: `(issued_at)`
- Index `git_credential_issues_igloo`: `(igloo_id, issued_at)`

### Table `goose_db_version`

Which migrations have run.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `integer` | no |  |
| `version_id` | `bigint` | no |  |
| `is_applied` | `boolean` | no |  |
| `tstamp` | `timestamp without time zone` | no | `now()` |

- `PRIMARY KEY (id)`

### Table `gpu_allocations`

Which igloo has which GPU.

| Column | Type | Null | Default |
|---|---|---|---|
| `gpu_id` | `uuid` | no |  |
| `igloo_id` | `uuid` | no |  |
| `slice` | `text` | no | `''::text` |
| `allocated_at` | `timestamp with time zone` | no | `now()` |
| `over_since` | `timestamp with time zone` | yes |  |

- `PRIMARY KEY (gpu_id, slice, igloo_id)`
- `FOREIGN KEY (gpu_id) REFERENCES gpus(id) ON DELETE CASCADE`
- `FOREIGN KEY (igloo_id) REFERENCES igloos(id) ON DELETE CASCADE`
- Index `gpu_allocations_igloo`: `(igloo_id)`

### Table `gpus`

The graphics cards of each Proxmox node, and what they are used for.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `node` | `text` | no |  |
| `pci_address` | `text` | no |  |
| `model` | `text` | no | `''::text` |
| `memory_gb` | `integer` | no | `0` |
| `driver` | `text` | no | `''::text` |
| `mig_capable` | `boolean` | no | `false` |
| `mode` | `text` | no | `'off'::text` |
| `mig_profile` | `text` | no | `''::text` |
| `mig_profiles` | `text[]` | no | `'{}'::text[]` |
| `slices_json` | `jsonb` | no | `'[]'::jsonb` |
| `state` | `text` | no | `'ready'::text` |
| `state_reason` | `text` | no | `''::text` |
| `seen_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`
- Unique index `gpus_node_pci_address_key`: `(node, pci_address)`

### Table `grants`

Granted access requests.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `user_id` | `uuid` | no |  |
| `request_id` | `uuid` | no |  |
| `field` | `text` | no |  |
| `value` | `jsonb` | no |  |
| `granted_by` | `uuid` | yes |  |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `expires_at` | `timestamp with time zone` | no |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (granted_by) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (request_id) REFERENCES access_requests(id) ON DELETE CASCADE`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `grants_user`: `(user_id, expires_at)`
- Unique index `grants_request_id_key`: `(request_id)`

### Table `group_budgets`

Monthly budgets.

| Column | Type | Null | Default |
|---|---|---|---|
| `group_id` | `uuid` | no |  |
| `amount` | `double precision` | yes |  |
| `alert_thresholds` | `integer[]` | no | `'{50,80,100}'::integer[]` |
| `version` | `integer` | no | `1` |
| `updated_by` | `uuid` | yes |  |
| `updated_at` | `timestamp with time zone` | no | `now()` |
| `change_request_id` | `uuid` | yes |  |

- `PRIMARY KEY (group_id)`
- `FOREIGN KEY (change_request_id) REFERENCES change_requests(id) ON DELETE SET NULL`
- `FOREIGN KEY (group_id) REFERENCES groups(id) ON DELETE CASCADE`
- `FOREIGN KEY (updated_by) REFERENCES users(id) ON DELETE SET NULL`

### Table `group_external_links`

Which directory groups fill which Iglu groups.

| Column | Type | Null | Default |
|---|---|---|---|
| `group_id` | `uuid` | no |  |
| `provider` | `text` | no |  |
| `group_ref` | `text` | no |  |
| `display_name` | `text` | no | `''::text` |

- `PRIMARY KEY (group_id, provider, group_ref)`
- `FOREIGN KEY (group_id) REFERENCES groups(id) ON DELETE CASCADE`
- Index `group_external_links_ref`: `(provider, group_ref)`

### Table `group_members`

Group membership.

| Column | Type | Null | Default |
|---|---|---|---|
| `group_id` | `uuid` | no |  |
| `user_id` | `uuid` | no |  |
| `expires_at` | `timestamp with time zone` | yes |  |
| `added_by` | `uuid` | yes |  |
| `added_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (group_id, user_id)`
- `FOREIGN KEY (added_by) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (group_id) REFERENCES groups(id) ON DELETE CASCADE`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `group_members_user`: `(user_id)`

### Table `group_owners`

Group ownership.

| Column | Type | Null | Default |
|---|---|---|---|
| `group_id` | `uuid` | no |  |
| `user_id` | `uuid` | no |  |

- `PRIMARY KEY (group_id, user_id)`
- `FOREIGN KEY (group_id) REFERENCES groups(id) ON DELETE CASCADE`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE RESTRICT`
- Index `group_owners_user`: `(user_id)`

### Table `group_parents`

Nested groups.

| Column | Type | Null | Default |
|---|---|---|---|
| `group_id` | `uuid` | no |  |
| `parent_group_id` | `uuid` | no |  |

- `PRIMARY KEY (group_id, parent_group_id)`
- `FOREIGN KEY (group_id) REFERENCES groups(id) ON DELETE CASCADE`
- `FOREIGN KEY (parent_group_id) REFERENCES groups(id) ON DELETE RESTRICT`
- Index `group_parents_parent`: `(parent_group_id)`

### Table `group_policies`

Which policies a group has.

| Column | Type | Null | Default |
|---|---|---|---|
| `group_id` | `uuid` | no |  |
| `policy_id` | `uuid` | no |  |

- `PRIMARY KEY (group_id, policy_id)`
- `FOREIGN KEY (group_id) REFERENCES groups(id) ON DELETE CASCADE`
- `FOREIGN KEY (policy_id) REFERENCES policies(id) ON DELETE RESTRICT`
- Index `group_policies_policy`: `(policy_id)`

### Table `group_quota_samples`

How much of its pooled quota a group used over time.

| Column | Type | Null | Default |
|---|---|---|---|
| `group_id` | `uuid` | no |  |
| `at` | `timestamp with time zone` | no |  |
| `running_cores` | `integer` | no |  |
| `running_memory_mb` | `integer` | no |  |
| `running_igloos` | `integer` | no |  |
| `total_disk_gb` | `integer` | no |  |
| `gpus` | `integer` | no |  |
| `sites` | `integer` | no | `0` |

- `PRIMARY KEY (group_id, at)`
- `FOREIGN KEY (group_id) REFERENCES groups(id) ON DELETE CASCADE`
- Index `group_quota_samples_at`: `(at)`

### Table `group_quotas`

Pooled team quotas.

| Column | Type | Null | Default |
|---|---|---|---|
| `group_id` | `uuid` | no |  |
| `running_cores` | `integer` | yes |  |
| `running_memory_gb` | `integer` | yes |  |
| `running_igloos` | `integer` | yes |  |
| `total_disk_gb` | `integer` | yes |  |
| `gpus` | `integer` | yes |  |
| `team_templates` | `integer` | yes |  |
| `sites` | `integer` | yes |  |
| `version` | `integer` | no | `1` |
| `updated_by` | `uuid` | yes |  |
| `change_request_id` | `uuid` | yes |  |
| `updated_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (group_id)`
- `FOREIGN KEY (change_request_id) REFERENCES change_requests(id) ON DELETE SET NULL`
- `FOREIGN KEY (group_id) REFERENCES groups(id) ON DELETE CASCADE`
- `FOREIGN KEY (updated_by) REFERENCES users(id) ON DELETE SET NULL`

### Table `group_spend`

What each group has spent this month, for its budget.

| Column | Type | Null | Default |
|---|---|---|---|
| `group_id` | `uuid` | no |  |
| `month` | `text` | no |  |
| `spent` | `double precision` | no |  |
| `updated_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (group_id)`
- `FOREIGN KEY (group_id) REFERENCES groups(id) ON DELETE CASCADE`

### Table `groups`

Groups and onboarding.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `name` | `text` | no |  |
| `description` | `text` | no | `''::text` |
| `is_builtin` | `boolean` | no | `false` |
| `cost_centre` | `text` | no | `''::text` |
| `version` | `integer` | no | `1` |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `default_persona` | `text` | yes |  |
| `welcome_message` | `text` | no | `''::text` |
| `onboarding_tutorials` | `text[]` | no | `'{}'::text[]` |
| `tour_mandatory` | `boolean` | no | `false` |

- `PRIMARY KEY (id)`
- Unique index `groups_name`: `(lower(name))`

### Table `home_ports`

The port of each app and site at home (extension spec §47).

| Column | Type | Null | Default |
|---|---|---|---|
| `port` | `integer` | no |  |
| `igloo_id` | `uuid` | yes |  |
| `app` | `text` | no | `''::text` |
| `site_id` | `uuid` | yes |  |
| `given_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (port)`
- `FOREIGN KEY (igloo_id) REFERENCES igloos(id) ON DELETE SET NULL`
- `FOREIGN KEY (site_id) REFERENCES sites(id) ON DELETE SET NULL`
- Unique index `home_ports_igloo_id_app_key`: `(igloo_id, app)`
- Unique index `home_ports_site_id_key`: `(site_id)`

### Table `idempotency_keys`

Safe retries.

| Column | Type | Null | Default |
|---|---|---|---|
| `user_id` | `uuid` | no |  |
| `key` | `text` | no |  |
| `operation` | `text` | no |  |
| `target` | `text` | no |  |
| `status` | `integer` | no | `0` |
| `body` | `bytea` | yes |  |
| `created_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (user_id, key)`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`

### Table `identities`

Sign-in accounts.

| Column | Type | Null | Default |
|---|---|---|---|
| `provider` | `text` | no |  |
| `subject` | `text` | no |  |
| `user_id` | `uuid` | no |  |
| `login` | `text` | no |  |
| `status` | `text` | no | `'active'::text` |
| `linked_at` | `timestamp with time zone` | no | `now()` |
| `refresh_token` | `bytea` | yes |  |
| `token_checked_at` | `timestamp with time zone` | yes |  |
| `access_token` | `bytea` | yes |  |
| `access_expires_at` | `timestamp with time zone` | yes |  |
| `issuer` | `text` | no | `generated: CASE WHEN (provider = 'oidc'::text) THEN split_part(subject, ' '::text, 1) ELSE ''::text END` |
| `token_client` | `text` | no | `''::text` |

- `PRIMARY KEY (provider, subject)`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `identities_user_id`: `(user_id)`
- Unique index `identities_user_provider`: `(user_id, provider)`

### Table `igloo_definitions`

Saved igloo configurations.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `owner_id` | `uuid` | no |  |
| `name` | `text` | no |  |
| `description` | `text` | no | `''::text` |
| `template_id` | `text` | no | `''::text` |
| `settings_json` | `jsonb` | no |  |
| `created_by` | `uuid` | yes |  |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `data_json` | `jsonb` | no | `'[]'::jsonb` |
| `sites_json` | `jsonb` | no | `'[]'::jsonb` |
| `jobs_json` | `jsonb` | no | `'[]'::jsonb` |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (owner_id) REFERENCES users(id) ON DELETE CASCADE`
- Unique index `igloo_definitions_owner_id_name_key`: `(owner_id, name)`

### Table `igloo_events`

Igloo lifecycle history.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `bigint` | no | `nextval('igloo_events_id_seq'::regclass)` |
| `igloo_id` | `uuid` | no |  |
| `ts` | `timestamp with time zone` | no | `now()` |
| `kind` | `text` | no |  |
| `data_json` | `jsonb` | no | `'{}'::jsonb` |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (igloo_id) REFERENCES igloos(id) ON DELETE CASCADE`
- Index `igloo_events_igloo`: `(igloo_id, ts DESC)`
- Index `igloo_events_setup_step`: `(ts) WHERE (kind = 'setup.step_ended'::text)`

### Table `igloo_exports`

Full exports of igloos on the export storage.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `igloo_id` | `uuid` | yes |  |
| `igloo_name` | `text` | no |  |
| `owner_id` | `uuid` | no |  |
| `exported_by` | `uuid` | yes |  |
| `reason` | `text` | no |  |
| `made_of` | `jsonb` | no |  |
| `status` | `text` | no | `'making'::text` |
| `storage` | `text` | no |  |
| `node` | `text` | no |  |
| `file` | `text` | no | `''::text` |
| `bytes` | `bigint` | no | `0` |
| `problem` | `text` | no | `''::text` |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `ended_at` | `timestamp with time zone` | yes |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (exported_by) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (igloo_id) REFERENCES igloos(id) ON DELETE SET NULL`
- `FOREIGN KEY (owner_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `igloo_exports_by`: `(exported_by)`
- Index `igloo_exports_igloo`: `(igloo_id)`
- Index `igloo_exports_owner`: `(owner_id)`

### Table `igloo_orphans`

Containers on Proxmox that no igloo owns.

| Column | Type | Null | Default |
|---|---|---|---|
| `vmid` | `integer` | no |  |
| `node` | `text` | no |  |
| `name` | `text` | no | `''::text` |
| `tags` | `text` | no | `''::text` |
| `first_seen` | `timestamp with time zone` | no | `now()` |
| `last_seen` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (vmid)`

### Table `igloo_personal`

What an igloo has of its owner's editor settings and dotfiles.

| Column | Type | Null | Default |
|---|---|---|---|
| `igloo_id` | `uuid` | no |  |
| `saved_hash` | `text` | yes |  |
| `missing_extensions` | `text[]` | no | `'{}'::text[]` |
| `files_due` | `boolean` | no | `false` |
| `extensions_due` | `boolean` | no | `false` |
| `dotfiles_due` | `boolean` | no | `false` |
| `tries` | `integer` | no | `0` |
| `problem` | `text` | no | `''::text` |
| `exported_at` | `timestamp with time zone` | no |  |
| `busy_until` | `timestamp with time zone` | no |  |
| `repo_extensions_due` | `boolean` | no | `false` |

- `PRIMARY KEY (igloo_id)`
- `FOREIGN KEY (igloo_id) REFERENCES igloos(id) ON DELETE CASCADE`

### Table `igloo_presets`

New-igloo presets.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `user_id` | `uuid` | no |  |
| `name` | `text` | no |  |
| `template_id` | `text` | no | `''::text` |
| `settings` | `jsonb` | no |  |
| `updated_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Unique index `igloo_presets_user_id_name_key`: `(user_id, name)`

### Table `igloo_runtimes`

Installed runtimes.

| Column | Type | Null | Default |
|---|---|---|---|
| `igloo_id` | `uuid` | no |  |
| `lang` | `text` | no |  |
| `version` | `text` | no |  |
| `source` | `text` | no |  |
| `installed_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (igloo_id, lang, version)`
- `FOREIGN KEY (igloo_id) REFERENCES igloos(id) ON DELETE CASCADE`
- `FOREIGN KEY (lang, version) REFERENCES runtimes(lang, version)`

### Table `igloo_setup`

The setup steps an igloo's repository declares.

| Column | Type | Null | Default |
|---|---|---|---|
| `igloo_id` | `uuid` | no |  |
| `provider` | `text` | no |  |
| `repo` | `text` | no |  |
| `ref` | `text` | no |  |
| `dir` | `text` | no |  |
| `file` | `text` | no |  |
| `sha256` | `text` | no |  |
| `config_json` | `jsonb` | no |  |
| `state` | `text` | no |  |
| `step` | `integer` | no | `0` |
| `run_id` | `uuid` | yes |  |
| `sent_at` | `timestamp with time zone` | yes |  |
| `heard_at` | `timestamp with time zone` | yes |  |
| `results_json` | `jsonb` | no | `'[]'::jsonb` |
| `updated_at` | `timestamp with time zone` | no |  |

- `PRIMARY KEY (igloo_id)`
- `FOREIGN KEY (igloo_id) REFERENCES igloos(id) ON DELETE CASCADE`
- Index `igloo_setup_open`: `(updated_at) WHERE (state = ANY (ARRAY['pending'::text, 'running'::text]))`
- Unique index `igloo_setup_run_id_key`: `(run_id)`

### Table `igloos`

Igloos.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `owner_id` | `uuid` | no |  |
| `name` | `text` | no |  |
| `description` | `text` | no | `''::text` |
| `kind` | `text` | no | `'normal'::text` |
| `workspace_kind` | `text` | no | `'lxc'::text` |
| `node` | `text` | no | `''::text` |
| `apps_json` | `jsonb` | no | `'[]'::jsonb` |
| `gpu_json` | `jsonb` | no | `'{}'::jsonb` |
| `pr_ref_json` | `jsonb` | no | `'{}'::jsonb` |
| `template_id` | `text` | no | `''::text` |
| `template_version` | `text` | no | `''::text` |
| `vmid` | `integer` | yes |  |
| `ip` | `inet` | yes |  |
| `mac` | `macaddr` | yes |  |
| `status` | `text` | no | `'queued'::text` |
| `status_at` | `timestamp with time zone` | no | `now()` |
| `status_detail` | `text` | no | `''::text` |
| `error` | `text` | no | `''::text` |
| `settings_json` | `jsonb` | no | `'{}'::jsonb` |
| `settings_hash` | `text` | no | `''::text` |
| `billing_group_id` | `uuid` | yes |  |
| `agent_token_hash` | `bytea` | yes |  |
| `agent_cert_fingerprint` | `text` | no | `''::text` |
| `agent_version` | `text` | no | `''::text` |
| `repo_refs_json` | `jsonb` | no | `'[]'::jsonb` |
| `legal_hold` | `boolean` | no | `false` |
| `quarantine_json` | `jsonb` | no | `'{}'::jsonb` |
| `saved_at` | `timestamp with time zone` | yes |  |
| `archive_ref` | `text` | no | `''::text` |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `last_active_at` | `timestamp with time zone` | no | `now()` |
| `expires_at` | `timestamp with time zone` | yes |  |
| `agent_control_sealed` | `bytea` | yes |  |
| `short_id` | `text` | yes | `generated: iglu_short_id(id)` |
| `delivered_secrets` | `text[]` | no | `'{}'::text[]` |
| `project_id` | `uuid` | yes |  |
| `data_files_hash` | `text` | no | `''::text` |
| `policy_versions_json` | `jsonb` | no | `'[]'::jsonb` |
| `wait_action` | `text` | yes |  |
| `wait_save_point` | `text` | yes |  |
| `wait_group_id` | `uuid` | yes |  |
| `wait_reason` | `text` | no | `''::text` |
| `wait_since` | `timestamp with time zone` | yes |  |
| `wait_until` | `timestamp with time zone` | yes |  |
| `wait_priority` | `smallint` | no | `0` |
| `restore_from` | `text` | yes |  |
| `practice` | `boolean` | no | `false` |
| `practice_tutorial` | `text` | yes |  |
| `network_cut_at` | `timestamp with time zone` | yes |  |
| `moved_from` | `uuid` | yes |  |
| `runtimes_json` | `jsonb` | no | `'{}'::jsonb` |
| `scm_providers` | `text[]` | no | `'{}'::text[]` |
| `save_points_bytes` | `bigint` | no | `0` |
| `finish_after_jobs` | `jsonb` | yes |  |
| `backups_bytes` | `bigint` | no | `0` |
| `backup_gap_since` | `timestamp with time zone` | yes |  |
| `duplicate_from` | `jsonb` | yes |  |
| `import_node` | `text` | yes |  |
| `archived_at` | `timestamp with time zone` | yes |  |
| `archive_vmid` | `integer` | yes |  |
| `archive_node` | `text` | yes |  |
| `archive_ip` | `inet` | yes |  |
| `archive_bytes` | `bigint` | no | `0` |
| `archive_notice` | `text` | no | `''::text` |
| `archive_notice_at` | `timestamp with time zone` | yes |  |
| `archive_is_backup` | `boolean` | no | `false` |
| `vmid_at` | `timestamp with time zone` | no | `now()` |
| `agent_protocol` | `integer` | no | `0` |
| `programs_point` | `text` | yes |  |
| `agent_rolled_back` | `boolean` | no | `false` |
| `wait_gpu` | `text` | no | `''::text` |
| `had_admin` | `boolean` | no | `false` |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (moved_from) REFERENCES igloos(id) ON DELETE SET NULL`
- `FOREIGN KEY (owner_id) REFERENCES users(id)`
- `FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE SET NULL`
- `FOREIGN KEY (wait_group_id) REFERENCES groups(id) ON DELETE SET NULL`
- Index `igloos_billing_group`: `(billing_group_id) WHERE (billing_group_id IS NOT NULL)`
- Index `igloos_owner`: `(owner_id)`
- Index `igloos_practice`: `(created_at) WHERE practice`
- Index `igloos_project`: `(project_id) WHERE (project_id IS NOT NULL)`
- Index `igloos_status`: `(status)`
- Index `igloos_waits`: `(wait_since, id) WHERE (wait_action IS NOT NULL)`
- Unique index `igloos_mac`: `(mac)`
- Unique index `igloos_owner_name`: `(owner_id, name)`
- Unique index `igloos_short_id_key`: `(short_id)`
- Unique index `igloos_vmid_key`: `(vmid)`

### Table `installation`

What the first start in the browser saved, and the passcode, HTTPS and backups of an Iglu at home.

| Column | Type | Null | Default |
|---|---|---|---|
| `one` | `boolean` | no | `true` |
| `kind` | `text` | no |  |
| `values_enc` | `bytea` | no |  |
| `set_up_at` | `timestamp with time zone` | no | `now()` |
| `owner_id` | `uuid` | yes |  |
| `passcode_hash` | `text` | yes |  |
| `passcode_anywhere` | `boolean` | no | `false` |
| `wrong_passcodes` | `integer` | no | `0` |
| `wrong_since` | `timestamp with time zone` | no | `now()` |
| `features_off` | `text[]` | no | `'{}'::text[]` |
| `https_ca_pem` | `text` | no | `''::text` |
| `https_key_enc` | `bytea` | no | `'\x'::bytea` |
| `https_hosts` | `text[]` | no | `'{}'::text[]` |
| `https_only` | `boolean` | no | `false` |
| `backup_passphrase_enc` | `bytea` | no | `'\x'::bytea` |
| `backup_folder` | `text` | no | `''::text` |
| `backup_at` | `timestamp with time zone` | yes |  |
| `backup_problem` | `text` | no | `''::text` |

- `PRIMARY KEY (one)`
- `FOREIGN KEY (owner_id) REFERENCES users(id)`

### Table `internal_ca`

The certificate authority Iglu makes for its own services.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `smallint` | no | `1` |
| `cert_pem` | `text` | no |  |
| `key_sealed` | `bytea` | no |  |
| `created_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`

### Table `ip_allocations`

Igloo addresses.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `bigint` | no | `nextval('ip_allocations_id_seq'::regclass)` |
| `ip` | `inet` | no |  |
| `igloo_id` | `uuid` | yes |  |
| `allocated_at` | `timestamp with time zone` | no | `now()` |
| `released_at` | `timestamp with time zone` | yes |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (igloo_id) REFERENCES igloos(id) ON DELETE SET NULL`
- Index `ip_allocations_igloo`: `(igloo_id) WHERE (released_at IS NULL)`
- Unique index `ip_allocations_active`: `(ip) WHERE (released_at IS NULL)`

### Table `job_runs`

Job history.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `job_id` | `uuid` | no |  |
| `igloo_id` | `uuid` | no |  |
| `owner_id` | `uuid` | no |  |
| `status` | `text` | no | `'queued'::text` |
| `reason` | `text` | no | `''::text` |
| `trigger` | `text` | no |  |
| `due_at` | `timestamp with time zone` | yes |  |
| `queued_at` | `timestamp with time zone` | no | `now()` |
| `started_at` | `timestamp with time zone` | yes |  |
| `ended_at` | `timestamp with time zone` | yes |  |
| `exit_code` | `integer` | yes |  |
| `log_ref` | `text` | no | `''::text` |
| `output_files_json` | `jsonb` | no | `'[]'::jsonb` |
| `heartbeat_at` | `timestamp with time zone` | yes |  |
| `igloo_was` | `text` | no |  |
| `start_asked_at` | `timestamp with time zone` | yes |  |
| `sent_at` | `timestamp with time zone` | yes |  |
| `settled_at` | `timestamp with time zone` | yes |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (igloo_id) REFERENCES igloos(id) ON DELETE CASCADE`
- `FOREIGN KEY (job_id) REFERENCES jobs(id) ON DELETE CASCADE`
- `FOREIGN KEY (owner_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `job_runs_going`: `(job_id, queued_at) WHERE (ended_at IS NULL)`
- Index `job_runs_history`: `(job_id, queued_at DESC)`
- Index `job_runs_open`: `(igloo_id) WHERE ((ended_at IS NULL) OR (settled_at IS NULL))`
- Index `job_runs_owner`: `(owner_id)`
- Unique index `job_runs_due`: `(job_id, due_at) WHERE (due_at IS NOT NULL)`

### Table `jobs`

Jobs a person's igloo runs.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `igloo_id` | `uuid` | no |  |
| `owner_id` | `uuid` | no |  |
| `name` | `text` | no |  |
| `type` | `text` | no |  |
| `argv_json` | `jsonb` | yes |  |
| `notebook_path` | `text` | yes |  |
| `params_json` | `jsonb` | no | `'{}'::jsonb` |
| `workdir` | `text` | no |  |
| `env_json` | `jsonb` | no | `'{}'::jsonb` |
| `schedule_cron` | `text` | no | `''::text` |
| `tz` | `text` | no | `'UTC'::text` |
| `starts_on` | `date` | yes |  |
| `ends_on` | `date` | yes |  |
| `timeout_minutes` | `integer` | no |  |
| `concurrency` | `text` | no | `'skip'::text` |
| `after_run` | `text` | no | `'return_to_previous'::text` |
| `notify_on` | `text[]` | no | `'{failure}'::text[]` |
| `output_files` | `text[]` | no | `'{}'::text[]` |
| `enabled` | `boolean` | no | `true` |
| `next_run_at` | `timestamp with time zone` | yes |  |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `updated_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (igloo_id) REFERENCES igloos(id) ON DELETE CASCADE`
- `FOREIGN KEY (owner_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `jobs_due`: `(next_run_at) WHERE (enabled AND (next_run_at IS NOT NULL))`
- Index `jobs_owner`: `(owner_id)`
- Unique index `jobs_name`: `(igloo_id, lower(name))`

### Table `live_relay`

The live console on servers other than the one that measures.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `integer` | no | `1` |
| `wanted_at` | `timestamp with time zone` | no | `now()` |
| `sampled_at` | `timestamp with time zone` | yes |  |
| `snapshot` | `bytea` | yes |  |
| `failure` | `text` | no | `''::text` |

- `PRIMARY KEY (id)`

### Table `naming_rules`

How new repositories and projects are named.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `text` | no |  |
| `name` | `text` | no |  |
| `applies_to` | `text` | no |  |
| `template` | `text` | no |  |
| `allowed_pattern` | `text` | no | `'^[a-z0-9][a-z0-9-]{1,62}[a-z0-9]$'::text` |
| `min_len` | `integer` | no | `3` |
| `max_len` | `integer` | no | `64` |
| `case` | `text` | no | `'lower'::text` |
| `separator` | `text` | no | `'-'::text` |
| `reserved_words` | `text[]` | no | `'{}'::text[]` |
| `uniqueness` | `text` | no | `'provider_org'::text` |
| `user_editable` | `text` | no | `'locked'::text` |
| `description` | `text` | no | `''::text` |
| `version` | `integer` | no | `1` |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `updated_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`
- Unique index `naming_rules_name`: `(lower(name))`

### Table `notification_mutes`

Notification preferences.

| Column | Type | Null | Default |
|---|---|---|---|
| `user_id` | `uuid` | no |  |
| `kind` | `text` | no |  |

- `PRIMARY KEY (user_id, kind)`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`

### Table `notification_reminders`

Reminders already sent.

| Column | Type | Null | Default |
|---|---|---|---|
| `key` | `text` | no |  |
| `sent_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (key)`

### Table `notifications`

Notifications.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `user_id` | `uuid` | no |  |
| `kind` | `text` | no |  |
| `title` | `text` | no |  |
| `body` | `text` | no | `''::text` |
| `link` | `text` | no | `''::text` |
| `severity` | `text` | no | `'info'::text` |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `read_at` | `timestamp with time zone` | yes |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `notifications_unread`: `(user_id) WHERE (read_at IS NULL)`
- Index `notifications_user`: `(user_id, created_at DESC, id DESC)`

### Table `object_versions`

Version history of governed objects.

| Column | Type | Null | Default |
|---|---|---|---|
| `object_type` | `text` | no |  |
| `object_id` | `text` | no |  |
| `version` | `integer` | no |  |
| `json` | `jsonb` | yes |  |
| `change_request_id` | `uuid` | yes |  |
| `applied_by` | `uuid` | yes |  |
| `applied_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (object_type, object_id, version)`
- `FOREIGN KEY (applied_by) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (change_request_id) REFERENCES change_requests(id) ON DELETE RESTRICT`

### Table `onboarding_progress`

First-run onboarding.

| Column | Type | Null | Default |
|---|---|---|---|
| `user_id` | `uuid` | no |  |
| `welcome` | `text` | no | `'pending'::text` |
| `welcome_at` | `timestamp with time zone` | yes |  |
| `steps` | `jsonb` | no | `'{}'::jsonb` |
| `checklist_dismissed_at` | `timestamp with time zone` | yes |  |
| `whats_new_seen` | `text` | no | `''::text` |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `updated_at` | `timestamp with time zone` | no | `now()` |
| `nudges_off` | `boolean` | no | `false` |
| `nudges_dismissed` | `text[]` | no | `'{}'::text[]` |

- `PRIMARY KEY (user_id)`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`

### Table `ops_freezes`

Freezes.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `scope` | `text` | no |  |
| `targets` | `text[]` | no | `'{}'::text[]` |
| `message` | `text` | no |  |
| `eta` | `timestamp with time zone` | yes |  |
| `starts_at` | `timestamp with time zone` | no | `now()` |
| `reason` | `text` | no | `''::text` |
| `stop_id` | `uuid` | yes |  |
| `created_by` | `uuid` | yes |  |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `lifted_at` | `timestamp with time zone` | yes |  |
| `lifted_by` | `uuid` | yes |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (lifted_by) REFERENCES users(id) ON DELETE SET NULL`
- Index `ops_freezes_open`: `(starts_at) WHERE (lifted_at IS NULL)`

### Table `ops_stop_items`

Emergency stop results.

| Column | Type | Null | Default |
|---|---|---|---|
| `stop_id` | `uuid` | no |  |
| `igloo_id` | `uuid` | no |  |
| `status` | `text` | no | `'pending'::text` |
| `error` | `text` | no | `''::text` |
| `finished_at` | `timestamp with time zone` | yes |  |

- `PRIMARY KEY (stop_id, igloo_id)`
- `FOREIGN KEY (igloo_id) REFERENCES igloos(id) ON DELETE CASCADE`
- `FOREIGN KEY (stop_id) REFERENCES ops_stops(id) ON DELETE CASCADE`

### Table `ops_stops`

Emergency stops.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `scope` | `text` | no |  |
| `targets` | `text[]` | no | `'{}'::text[]` |
| `mode` | `text` | no |  |
| `reason` | `text` | no |  |
| `created_by` | `uuid` | yes |  |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `finished_at` | `timestamp with time zone` | yes |  |
| `server_id` | `uuid` | yes |  |
| `restored_at` | `timestamp with time zone` | yes |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL`

### Table `package_profiles`

Which package registries people with a policy use.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `text` | no |  |
| `name` | `text` | no |  |
| `description` | `text` | no | `''::text` |
| `entries_json` | `jsonb` | no | `'{}'::jsonb` |
| `extra_config_json` | `jsonb` | no | `'{}'::jsonb` |
| `version` | `integer` | no | `1` |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `updated_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`
- Unique index `package_profiles_name`: `(lower(name))`

### Table `package_registries`

The package registries igloos install from.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `text` | no |  |
| `name` | `text` | no |  |
| `ecosystem` | `text` | no |  |
| `url` | `text` | no |  |
| `auth_type` | `text` | no | `'none'::text` |
| `auth_secret_name` | `text` | no | `''::text` |
| `trusted_host` | `boolean` | no | `false` |
| `is_public_upstream` | `boolean` | no | `false` |
| `notes` | `text` | no | `''::text` |
| `enabled` | `boolean` | no | `true` |
| `version` | `integer` | no | `1` |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `updated_at` | `timestamp with time zone` | no | `now()` |
| `ca_bundle_name` | `text` | yes |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (ca_bundle_name) REFERENCES ca_bundles(id)`
- Unique index `package_registries_name`: `(lower(name))`

### Table `pending_memberships`

Invited people's groups.

| Column | Type | Null | Default |
|---|---|---|---|
| `pending_user_id` | `uuid` | no |  |
| `group_id` | `uuid` | no |  |
| `expires_at` | `timestamp with time zone` | yes |  |

- `PRIMARY KEY (pending_user_id, group_id)`
- `FOREIGN KEY (group_id) REFERENCES groups(id) ON DELETE CASCADE`
- `FOREIGN KEY (pending_user_id) REFERENCES pending_users(id) ON DELETE CASCADE`
- Index `pending_memberships_group`: `(group_id)`

### Table `pending_role_assignments`

Invited people's roles.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `pending_user_id` | `uuid` | no |  |
| `role_id` | `uuid` | no |  |
| `scope_json` | `jsonb` | no | `'{"type": "global"}'::jsonb` |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (pending_user_id) REFERENCES pending_users(id) ON DELETE CASCADE`
- `FOREIGN KEY (role_id) REFERENCES roles(id) ON DELETE CASCADE`
- Index `pending_role_assignments_user`: `(pending_user_id)`

### Table `pending_users`

Invitations before first sign-in.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `email_normalised` | `text` | no |  |
| `resolved_oid` | `text` | yes |  |
| `github_login` | `text` | yes |  |
| `display_name` | `text` | no | `''::text` |
| `department` | `text` | no | `''::text` |
| `persona` | `text` | yes |  |
| `welcome_note` | `text` | no | `''::text` |
| `note` | `text` | no | `''::text` |
| `active_from` | `date` | yes |  |
| `expires_at` | `timestamp with time zone` | yes |  |
| `invited_by` | `uuid` | yes |  |
| `status` | `text` | no | `'pending'::text` |
| `claimed_user_id` | `uuid` | yes |  |
| `claimed_at` | `timestamp with time zone` | yes |  |
| `applied_at` | `timestamp with time zone` | yes |  |
| `lapsed_at` | `timestamp with time zone` | yes |  |
| `match_method` | `text` | yes |  |
| `lookup_result` | `text` | yes |  |
| `last_lookup_at` | `timestamp with time zone` | yes |  |
| `version` | `integer` | no | `1` |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `updated_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (claimed_user_id) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (invited_by) REFERENCES users(id) ON DELETE SET NULL`
- Unique index `pending_users_email`: `(email_normalised) WHERE (status = 'pending'::text)`
- Unique index `pending_users_github`: `(github_login) WHERE (status = 'pending'::text)`
- Unique index `pending_users_oid`: `(resolved_oid) WHERE (status = 'pending'::text)`

### Table `personal_secrets`

A person's own secrets.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no |  |
| `user_id` | `uuid` | no |  |
| `name` | `text` | no |  |
| `value_enc` | `bytea` | no |  |
| `description` | `text` | no | `''::text` |
| `delivery` | `text` | no | `'env'::text` |
| `igloo_ids` | `uuid[]` | yes |  |
| `expires_at` | `timestamp with time zone` | yes |  |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `rotated_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Unique index `personal_secrets_user_id_name_key`: `(user_id, name)`

### Table `platform_logs`

Iglu's own logs for the live console.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `bigint` | no |  |
| `ts` | `timestamp with time zone` | no |  |
| `level` | `text` | no |  |
| `event` | `text` | no | `''::text` |
| `msg` | `text` | no | `''::text` |
| `line` | `jsonb` | no |  |

- `PRIMARY KEY (id)`
- Index `platform_logs_igloo`: `(((line ->> 'igloo_id'::text)), ts DESC) WHERE ((line ->> 'igloo_id'::text) IS NOT NULL)`
- Index `platform_logs_ts`: `(ts DESC)`

### Table `policies`

Policies.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `name` | `text` | no |  |
| `description` | `text` | no | `''::text` |
| `kind` | `text` | no |  |
| `fields` | `jsonb` | no | `'{}'::jsonb` |
| `is_builtin` | `boolean` | no | `false` |
| `version` | `integer` | no | `1` |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `updated_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`
- Unique index `policies_name`: `(lower(name))`

### Table `privacy_erasures`

Erasure requests and certificates.

| Column | Type | Null | Default |
|---|---|---|---|
| `user_id` | `uuid` | no |  |
| `requested_by` | `uuid` | yes |  |
| `requested_at` | `timestamp with time zone` | no | `now()` |
| `finished_at` | `timestamp with time zone` | yes |  |
| `certificate` | `jsonb` | yes |  |

- `PRIMARY KEY (user_id)`

### Table `privacy_exports`

Personal data exports waiting to be downloaded.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `subject_id` | `uuid` | no |  |
| `requested_by` | `uuid` | no |  |
| `file_name` | `text` | no |  |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `expires_at` | `timestamp with time zone` | no |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (requested_by) REFERENCES users(id) ON DELETE CASCADE`
- `FOREIGN KEY (subject_id) REFERENCES users(id) ON DELETE CASCADE`

### Table `privacy_purge_runs`

What each daily purge deleted.

| Column | Type | Null | Default |
|---|---|---|---|
| `day` | `date` | no |  |
| `started_at` | `timestamp with time zone` | no |  |
| `finished_at` | `timestamp with time zone` | yes |  |
| `report_json` | `jsonb` | no | `'{}'::jsonb` |

- `PRIMARY KEY (day)`

### Table `problem_reports`

Report a problem.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `user_id` | `uuid` | no |  |
| `igloo_id` | `uuid` | yes |  |
| `igloo_name` | `text` | no | `''::text` |
| `diagnostics` | `text` | no |  |
| `description` | `text` | no | `''::text` |
| `status` | `text` | no | `'draft'::text` |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `sent_at` | `timestamp with time zone` | yes |  |
| `closed_at` | `timestamp with time zone` | yes |  |
| `closed_by` | `uuid` | yes |  |
| `closed_note` | `text` | no | `''::text` |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (closed_by) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (igloo_id) REFERENCES igloos(id) ON DELETE SET NULL`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `problem_reports_closed_by`: `(closed_by) WHERE (closed_by IS NOT NULL)`
- Index `problem_reports_igloo`: `(igloo_id) WHERE (igloo_id IS NOT NULL)`
- Index `problem_reports_status`: `(status, sent_at DESC)`
- Index `problem_reports_user`: `(user_id, sent_at DESC)`
- Unique index `problem_reports_draft`: `(user_id) WHERE (status = 'draft'::text)`

### Table `project_members`

Project collaborators.

| Column | Type | Null | Default |
|---|---|---|---|
| `project_id` | `uuid` | no |  |
| `user_id` | `uuid` | no |  |
| `added_by` | `uuid` | yes |  |
| `added_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (project_id, user_id)`
- `FOREIGN KEY (added_by) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `project_members_user`: `(user_id)`

### Table `project_repos`

Repositories linked to projects.

| Column | Type | Null | Default |
|---|---|---|---|
| `project_id` | `uuid` | no |  |
| `provider` | `text` | no |  |
| `full_name` | `text` | no |  |
| `web_url` | `text` | no | `''::text` |
| `clone_url` | `text` | no | `''::text` |
| `created` | `boolean` | no | `false` |
| `added_by` | `uuid` | yes |  |
| `added_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (project_id, provider, full_name)`
- `FOREIGN KEY (added_by) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE`

### Table `project_setups`

New-project setup steps.

| Column | Type | Null | Default |
|---|---|---|---|
| `project_id` | `uuid` | no |  |
| `location_id` | `text` | no |  |
| `naming_rule_id` | `text` | no |  |
| `template_id` | `text` | no | `''::text` |
| `provider` | `text` | no |  |
| `full_name` | `text` | no |  |
| `visibility` | `text` | no |  |
| `default_branch` | `text` | no |  |
| `repo_step` | `text` | no |  |
| `team_step` | `text` | no |  |
| `commit_step` | `text` | no |  |
| `problem` | `text` | no | `''::text` |
| `updated_at` | `timestamp with time zone` | no | `now()` |
| `protection_profile_id` | `text` | no | `''::text` |
| `protect_step` | `text` | no | `'skipped'::text` |
| `protect_problem` | `text` | no | `''::text` |
| `protect_checked_at` | `timestamp with time zone` | yes |  |

- `PRIMARY KEY (project_id)`
- `FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE`
- Index `project_setups_protection`: `(protect_checked_at) WHERE (protect_step = 'pending'::text)`

### Table `projects`

Projects.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `name` | `text` | no |  |
| `slug` | `text` | no |  |
| `description` | `text` | no | `''::text` |
| `owner_id` | `uuid` | no |  |
| `group_id` | `uuid` | yes |  |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `archived_at` | `timestamp with time zone` | yes |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (group_id) REFERENCES groups(id) ON DELETE SET NULL`
- `FOREIGN KEY (owner_id) REFERENCES users(id)`
- Index `projects_owner`: `(owner_id)`
- Unique index `projects_slug_key`: `(slug)`

### Table `rate_limits`

Limits on sign-ins, downloads, decisions and AI tool calls, counted by all servers together.

| Column | Type | Null | Default |
|---|---|---|---|
| `key` | `text` | no |  |
| `tokens` | `double precision` | no |  |
| `allowed` | `boolean` | no |  |
| `at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (key)`

### Table `repo_locations`

Where people may make new repositories.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `text` | no |  |
| `name` | `text` | no |  |
| `provider` | `text` | no |  |
| `org` | `text` | no |  |
| `ado_project` | `text` | no | `''::text` |
| `github_team_slug` | `text` | no | `''::text` |
| `default_visibility` | `text` | no | `'private'::text` |
| `allowed_visibilities` | `text[]` | no | `'{private}'::text[]` |
| `default_branch` | `text` | no | `'main'::text` |
| `branch_protection_profile_id` | `text` | no | `''::text` |
| `description` | `text` | no | `''::text` |
| `enabled` | `boolean` | no | `true` |
| `version` | `integer` | no | `1` |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `updated_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`
- Unique index `repo_locations_name`: `(lower(name))`

### Table `repo_template_archives`

Uploaded repository starters.

| Column | Type | Null | Default |
|---|---|---|---|
| `sha256` | `text` | no |  |
| `sealed` | `bytea` | no |  |
| `bytes` | `integer` | no |  |
| `files` | `integer` | no |  |
| `uploaded_by` | `uuid` | yes |  |
| `created_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (sha256)`
- `FOREIGN KEY (uploaded_by) REFERENCES users(id) ON DELETE SET NULL`

### Table `repo_templates`

The files a new repository starts with.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `text` | no |  |
| `name` | `text` | no |  |
| `description` | `text` | no | `''::text` |
| `source` | `text` | no |  |
| `ref` | `text` | no | `''::text` |
| `placeholders` | `text[]` | no | `'{}'::text[]` |
| `suggested_igloo_template` | `text` | no | `''::text` |
| `enabled` | `boolean` | no | `true` |
| `version` | `integer` | no | `1` |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `updated_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`
- Unique index `repo_templates_name`: `(lower(name))`

### Table `restore_drill_samples`

What each restore drill restored and what was wrong with it.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `drill_id` | `uuid` | no |  |
| `position` | `smallint` | no |  |
| `igloo_id` | `uuid` | yes |  |
| `igloo_name` | `text` | no |  |
| `backup` | `text` | no |  |
| `backup_at` | `timestamp with time zone` | no |  |
| `tries` | `smallint` | no | `1` |
| `started_at` | `timestamp with time zone` | no | `now()` |
| `finished_at` | `timestamp with time zone` | yes |  |
| `result` | `text` | no | `''::text` |
| `detail` | `text` | no | `''::text` |
| `node` | `text` | no | `''::text` |
| `vmid` | `integer` | yes |  |
| `ip` | `inet` | yes |  |
| `mac` | `macaddr` | yes |  |
| `booted_at` | `timestamp with time zone` | yes |  |
| `cert_fingerprint` | `text` | no | `''::text` |
| `control_sealed` | `bytea` | yes |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (drill_id) REFERENCES restore_drills(id) ON DELETE CASCADE`
- `FOREIGN KEY (igloo_id) REFERENCES igloos(id) ON DELETE SET NULL`
- Unique index `restore_drill_samples_drill_id_position_key`: `(drill_id, "position")`

### Table `restore_drills`

Restore drills, which show that backups work.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `at` | `timestamp with time zone` | no | `now()` |
| `scheduled` | `boolean` | no |  |
| `requested_by` | `uuid` | yes |  |
| `finished_at` | `timestamp with time zone` | yes |  |
| `result` | `text` | no | `''::text` |
| `detail` | `text` | no | `''::text` |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (requested_by) REFERENCES users(id) ON DELETE SET NULL`
- Index `restore_drills_at`: `(at)`
- Unique index `restore_drills_one`: `((true)) WHERE (finished_at IS NULL)`

### Table `role_activations`

Eligible role activations.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `assignment_id` | `uuid` | no |  |
| `user_id` | `uuid` | no |  |
| `reason` | `text` | no |  |
| `activated_at` | `timestamp with time zone` | no |  |
| `expires_at` | `timestamp with time zone` | no |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (assignment_id) REFERENCES role_assignments(id) ON DELETE CASCADE`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `role_activations_holder`: `(assignment_id, user_id, expires_at)`

### Table `role_assignments`

Roles.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `role_id` | `uuid` | no |  |
| `principal_type` | `text` | no |  |
| `principal_id` | `text` | no |  |
| `scope_json` | `jsonb` | no | `'{"type": "global"}'::jsonb` |
| `eligible` | `boolean` | no | `false` |
| `max_activation_hours` | `integer` | no | `4` |
| `expires_at` | `timestamp with time zone` | yes |  |
| `reason` | `text` | no | `''::text` |
| `created_by` | `uuid` | yes |  |
| `change_request_id` | `uuid` | yes |  |
| `created_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (change_request_id) REFERENCES change_requests(id) ON DELETE SET NULL`
- `FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (role_id) REFERENCES roles(id) ON DELETE RESTRICT`
- Index `role_assignments_principal`: `(principal_type, principal_id)`
- Index `role_assignments_role`: `(role_id)`

### Table `role_parents`

Nested roles.

| Column | Type | Null | Default |
|---|---|---|---|
| `role_id` | `uuid` | no |  |
| `parent_role_id` | `uuid` | no |  |

- `PRIMARY KEY (role_id, parent_role_id)`
- `FOREIGN KEY (parent_role_id) REFERENCES roles(id) ON DELETE RESTRICT`
- `FOREIGN KEY (role_id) REFERENCES roles(id) ON DELETE CASCADE`
- Index `role_parents_parent`: `(parent_role_id)`

### Table `roles`

Roles and their permissions.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `name` | `text` | no |  |
| `description` | `text` | no | `''::text` |
| `permissions_json` | `jsonb` | no | `'[]'::jsonb` |
| `is_builtin` | `boolean` | no | `false` |
| `version` | `integer` | no | `1` |

- `PRIMARY KEY (id)`
- Unique index `roles_name_key`: `(name)`

### Table `runtime_rollout_igloos`

Runtime rollout results.

| Column | Type | Null | Default |
|---|---|---|---|
| `lang` | `text` | no |  |
| `version` | `text` | no |  |
| `igloo_id` | `uuid` | no |  |
| `from_version` | `text` | no |  |
| `ok` | `boolean` | no |  |
| `error` | `text` | no | `''::text` |
| `at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (lang, version, igloo_id)`
- `FOREIGN KEY (igloo_id) REFERENCES igloos(id) ON DELETE CASCADE`
- `FOREIGN KEY (lang, version) REFERENCES runtime_rollouts(lang, version) ON DELETE CASCADE`

### Table `runtime_rollouts`

Runtime versions being installed in many igloos.

| Column | Type | Null | Default |
|---|---|---|---|
| `lang` | `text` | no |  |
| `version` | `text` | no |  |
| `stage` | `integer` | no | `5` |
| `started_at` | `timestamp with time zone` | no | `now()` |
| `stage_at` | `timestamp with time zone` | no | `now()` |
| `paused_reason` | `text` | no | `''::text` |
| `completed_at` | `timestamp with time zone` | yes |  |

- `PRIMARY KEY (lang, version)`
- `FOREIGN KEY (lang, version) REFERENCES runtimes(lang, version) ON DELETE CASCADE`

### Table `runtimes`

The runtime catalogue.

| Column | Type | Null | Default |
|---|---|---|---|
| `lang` | `text` | no |  |
| `version` | `text` | no |  |
| `status` | `text` | no | `'supported'::text` |
| `artifact_ref` | `text` | no | `''::text` |
| `sha256` | `text` | no | `''::text` |
| `signature_ok` | `boolean` | no | `false` |
| `eol_date` | `date` | yes |  |
| `notes` | `text` | no | `''::text` |
| `published_at` | `timestamp with time zone` | yes |  |
| `published_by` | `uuid` | yes |  |
| `change_request_id` | `uuid` | yes |  |
| `blocked_at` | `timestamp with time zone` | yes |  |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `scan_json` | `jsonb` | yes |  |
| `scanned_at` | `timestamp with time zone` | yes |  |
| `windows_sha256` | `text` | no | `''::text` |
| `windows_signature_ok` | `boolean` | no | `false` |
| `windows_scan_json` | `jsonb` | yes |  |
| `windows_scanned_at` | `timestamp with time zone` | yes |  |
| `windows_published_at` | `timestamp with time zone` | yes |  |

- `PRIMARY KEY (lang, version)`
- `FOREIGN KEY (published_by) REFERENCES users(id) ON DELETE SET NULL`

### Table `scim_errors`

What the identity provider was refused over SCIM lately.

| Column | Type | Null | Default |
|---|---|---|---|
| `what` | `text` | no |  |
| `times` | `bigint` | no | `1` |
| `last_at` | `timestamp with time zone` | no |  |

- `PRIMARY KEY (what)`

### Table `scim_group_members`

Group memberships as the provider sends them.

| Column | Type | Null | Default |
|---|---|---|---|
| `group_id` | `uuid` | no |  |
| `person_id` | `uuid` | no |  |

- `PRIMARY KEY (group_id, person_id)`
- `FOREIGN KEY (group_id) REFERENCES scim_groups(id) ON DELETE CASCADE`
- `FOREIGN KEY (person_id) REFERENCES scim_people(id) ON DELETE CASCADE`
- Index `scim_group_members_person`: `(person_id)`

### Table `scim_groups`

The groups the identity provider sends over SCIM.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `external_id` | `text` | no | `''::text` |
| `display_name` | `text` | no |  |
| `created_at` | `timestamp with time zone` | no |  |
| `changed_at` | `timestamp with time zone` | no |  |

- `PRIMARY KEY (id)`

### Table `scim_people`

The directory of the people who may use Iglu.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `subject` | `text` | yes |  |
| `external_id` | `text` | no | `''::text` |
| `user_name` | `text` | no |  |
| `display_name` | `text` | no | `''::text` |
| `given_name` | `text` | no | `''::text` |
| `family_name` | `text` | no | `''::text` |
| `email` | `text` | no | `''::text` |
| `job_title` | `text` | no | `''::text` |
| `user_type` | `text` | no | `''::text` |
| `department` | `text` | no | `''::text` |
| `cost_centre` | `text` | no | `''::text` |
| `manager` | `text` | no | `''::text` |
| `active` | `boolean` | no | `true` |
| `created_at` | `timestamp with time zone` | no |  |
| `changed_at` | `timestamp with time zone` | no |  |
| `deleted_at` | `timestamp with time zone` | yes |  |

- `PRIMARY KEY (id)`
- Unique index `scim_people_external_id`: `(external_id) WHERE ((deleted_at IS NULL) AND (external_id <> ''::text))`
- Unique index `scim_people_subject_key`: `(subject)`
- Unique index `scim_people_user_name`: `(lower(user_name)) WHERE (deleted_at IS NULL)`

### Table `scim_tokens`

Tokens the identity provider pushes its directory with, as hashes.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `hash` | `bytea` | no |  |
| `issuer` | `text` | no |  |
| `label` | `text` | no |  |
| `addresses` | `text[]` | no | `'{}'::text[]` |
| `created_by` | `uuid` | yes |  |
| `created_at` | `timestamp with time zone` | no |  |
| `expires_at` | `timestamp with time zone` | no |  |
| `last_used_at` | `timestamp with time zone` | yes |  |
| `revoked_at` | `timestamp with time zone` | yes |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL`
- Unique index `scim_tokens_hash_key`: `(hash)`

### Table `search_index`

Global search.

| Column | Type | Null | Default |
|---|---|---|---|
| `object_type` | `text` | no |  |
| `object_id` | `text` | no |  |
| `owner_id` | `uuid` | yes |  |
| `scope_group_ids` | `uuid[]` | no | `'{}'::uuid[]` |
| `cost_centre` | `text` | no | `''::text` |
| `title` | `text` | no |  |
| `subtitle` | `text` | no | `''::text` |
| `keywords` | `text` | no | `''::text` |
| `tsv` | `tsvector` | yes | `generated: ((setweight(to_tsvector('simple'::regconfig, title), 'A'::"char") \|\| setweight(to_tsvector('simple'::regconfig, subtitle), 'B'::"char")) \|\| setweight(to_tsvector('simple'::regconfig, keywords), 'C'::"char"))` |
| `updated_at` | `timestamp with time zone` | no | `now()` |
| `suspended` | `boolean` | no | `false` |

- `PRIMARY KEY (object_type, object_id)`
- `FOREIGN KEY (owner_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `search_index_owner`: `(owner_id) WHERE (owner_id IS NOT NULL)`
- Index (gin) `search_index_title`: `(lower(title) gin_trgm_ops)`
- Index (gin) `search_index_tsv`: `(tsv)`

### Table `search_pins`

Pinned search results.

| Column | Type | Null | Default |
|---|---|---|---|
| `user_id` | `uuid` | no |  |
| `object_type` | `text` | no |  |
| `object_id` | `text` | no |  |
| `pinned_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (user_id, object_type, object_id)`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`

### Table `search_recent`

Recent search results.

| Column | Type | Null | Default |
|---|---|---|---|
| `user_id` | `uuid` | no |  |
| `object_type` | `text` | no |  |
| `object_id` | `text` | no |  |
| `used_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (user_id, object_type, object_id)`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`

### Table `secret_scan_events`

Secret-scan finding ids (never the secret).

| Column | Type | Null | Default |
|---|---|---|---|
| `igloo_id` | `uuid` | no |  |
| `event_id` | `text` | no |  |
| `seen_at` | `timestamp with time zone` | no | `now()` |
| `blocked` | `boolean` | no | `false` |

- `PRIMARY KEY (igloo_id, event_id)`
- Index `secret_scan_events_seen`: `(seen_at)`

### Table `secrets_catalog`

The secrets catalogue (names only).

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `text` | no |  |
| `name` | `text` | no |  |
| `description` | `text` | no | `''::text` |
| `keyvault_secret_name` | `text` | no |  |
| `env_var_name` | `text` | no |  |
| `owner_user_id` | `uuid` | yes |  |
| `classification` | `text` | no | `'confidential'::text` |
| `version` | `integer` | no | `1` |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `updated_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (owner_user_id) REFERENCES users(id) ON DELETE SET NULL`
- Unique index `secrets_catalog_env_var`: `(env_var_name)`
- Unique index `secrets_catalog_name`: `(lower(name))`

### Table `server_instances`

The Iglu servers that share the database, for each other.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no |  |
| `host` | `text` | no |  |
| `version` | `text` | no |  |
| `started_at` | `timestamp with time zone` | no | `now()` |
| `seen_at` | `timestamp with time zone` | no | `now()` |
| `leads` | `boolean` | no | `false` |
| `report_json` | `jsonb` | no | `'{}'::jsonb` |

- `PRIMARY KEY (id)`

### Table `server_keys`

Data keys that belong to the server.

| Column | Type | Null | Default |
|---|---|---|---|
| `name` | `text` | no |  |
| `key_enc` | `bytea` | no |  |
| `created_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (name)`

### Table `sessions`

Signed-in sessions.

| Column | Type | Null | Default |
|---|---|---|---|
| `id_hash` | `bytea` | no |  |
| `user_id` | `uuid` | no |  |
| `auth_provider` | `text` | no |  |
| `ip` | `inet` | yes |  |
| `user_agent` | `text` | no |  |
| `created_at` | `timestamp with time zone` | no |  |
| `last_seen_at` | `timestamp with time zone` | no |  |
| `expires_at` | `timestamp with time zone` | no |  |
| `authenticated_at` | `timestamp with time zone` | yes |  |
| `was` | `bytea[]` | no | `'{}'::bytea[]` |

- `PRIMARY KEY (id_hash)`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `sessions_expires_at`: `(expires_at)`
- Index `sessions_user_id`: `(user_id)`

### Table `setting_ceilings`

Setting ceilings.

| Column | Type | Null | Default |
|---|---|---|---|
| `key` | `text` | no |  |
| `value_json` | `jsonb` | no |  |
| `updated_by` | `uuid` | yes |  |
| `updated_at` | `timestamp with time zone` | no | `now()` |
| `change_request_id` | `uuid` | yes |  |

- `PRIMARY KEY (key)`
- `FOREIGN KEY (change_request_id) REFERENCES change_requests(id) ON DELETE SET NULL`
- `FOREIGN KEY (updated_by) REFERENCES users(id) ON DELETE SET NULL`

### Table `settings`

Settings.

| Column | Type | Null | Default |
|---|---|---|---|
| `key` | `text` | no |  |
| `value_json` | `jsonb` | no |  |
| `updated_by` | `uuid` | yes |  |
| `updated_at` | `timestamp with time zone` | no | `now()` |
| `change_request_id` | `uuid` | yes |  |

- `PRIMARY KEY (key)`
- `FOREIGN KEY (change_request_id) REFERENCES change_requests(id) ON DELETE SET NULL`
- `FOREIGN KEY (updated_by) REFERENCES users(id) ON DELETE SET NULL`

### Table `setup_progress`

Which setup steps are done.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `boolean` | no | `true` |
| `steps` | `jsonb` | no | `'{}'::jsonb` |
| `updated_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`

### Table `shares`

Igloos shared read only.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `igloo_id` | `uuid` | no |  |
| `grantee_user_id` | `uuid` | no |  |
| `mode` | `text` | no | `'view'::text` |
| `message` | `text` | no | `''::text` |
| `created_by` | `uuid` | no |  |
| `created_at` | `timestamp with time zone` | no |  |
| `expires_at` | `timestamp with time zone` | no |  |
| `last_viewed_at` | `timestamp with time zone` | yes |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE CASCADE`
- `FOREIGN KEY (grantee_user_id) REFERENCES users(id) ON DELETE CASCADE`
- `FOREIGN KEY (igloo_id) REFERENCES igloos(id) ON DELETE CASCADE`
- Index `shares_grantee`: `(grantee_user_id)`
- Unique index `shares_igloo_id_grantee_user_id_key`: `(igloo_id, grantee_user_id)`

### Table `sign_in_events`

Telling failed sign-ins and new places.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `bigint` | no |  |
| `at` | `timestamp with time zone` | no |  |
| `user_id` | `uuid` | yes |  |
| `provider` | `text` | no |  |
| `outcome` | `text` | no |  |
| `network` | `text` | no |  |
| `country` | `text` | no | `''::text` |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `sign_in_events_at`: `(at)`
- Index `sign_in_events_user`: `(user_id, at)`

### Table `sign_in_tests`

The last test of the OpenID Connect sign-in.

| Column | Type | Null | Default |
|---|---|---|---|
| `provider` | `text` | no |  |
| `settings_hash` | `text` | no |  |
| `passed` | `boolean` | no |  |
| `report_json` | `jsonb` | no |  |
| `tested_by` | `uuid` | no |  |
| `tested_at` | `timestamp with time zone` | no |  |

- `PRIMARY KEY (provider)`
- `FOREIGN KEY (tested_by) REFERENCES users(id) ON DELETE CASCADE`

### Table `site_blobs`

Published snapshot files.

| Column | Type | Null | Default |
|---|---|---|---|
| `site_id` | `uuid` | no |  |
| `sha256` | `bytea` | no |  |
| `size` | `bigint` | no |  |
| `sealed` | `bytea` | no |  |

- `PRIMARY KEY (site_id, sha256)`
- `FOREIGN KEY (site_id) REFERENCES sites(id) ON DELETE CASCADE`

### Table `site_health_checks`

The last health checks of hosted sites.

| Column | Type | Null | Default |
|---|---|---|---|
| `site_id` | `uuid` | no |  |
| `checked_at` | `timestamp with time zone` | no |  |

- `PRIMARY KEY (site_id)`

### Table `site_names`

Web names.

| Column | Type | Null | Default |
|---|---|---|---|
| `name` | `text` | no |  |
| `kind` | `text` | no |  |
| `site_id` | `uuid` | yes |  |
| `owner_group` | `uuid` | yes |  |
| `reason` | `text` | no | `''::text` |
| `created_by` | `uuid` | yes |  |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `until` | `timestamp with time zone` | yes |  |

- `PRIMARY KEY (name)`
- `FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (owner_group) REFERENCES groups(id) ON DELETE CASCADE`
- `FOREIGN KEY (site_id) REFERENCES sites(id) ON DELETE CASCADE`

### Table `site_request_hours`

Hourly request counts.

| Column | Type | Null | Default |
|---|---|---|---|
| `site_id` | `uuid` | no |  |
| `hour` | `timestamp with time zone` | no |  |
| `requests` | `bigint` | no | `0` |
| `errors` | `bigint` | no | `0` |
| `bytes` | `bigint` | no | `0` |
| `updated_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (site_id, hour)`
- `FOREIGN KEY (site_id) REFERENCES sites(id) ON DELETE CASCADE`
- Index `site_request_hours_hour`: `(hour)`

### Table `site_sessions`

Signed-in site visits.

| Column | Type | Null | Default |
|---|---|---|---|
| `hash` | `bytea` | no |  |
| `site_id` | `uuid` | no |  |
| `user_id` | `uuid` | no |  |
| `session_hash` | `bytea` | no |  |
| `inspect` | `boolean` | no | `false` |
| `expires_at` | `timestamp with time zone` | no |  |

- `PRIMARY KEY (hash)`
- `FOREIGN KEY (session_hash) REFERENCES sessions(id_hash) ON UPDATE CASCADE ON DELETE CASCADE`
- `FOREIGN KEY (site_id) REFERENCES sites(id) ON DELETE CASCADE`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `site_sessions_expires_at`: `(expires_at)`

### Table `site_tickets`

Site sign-in tickets.

| Column | Type | Null | Default |
|---|---|---|---|
| `hash` | `bytea` | no |  |
| `site_id` | `uuid` | no |  |
| `user_id` | `uuid` | no |  |
| `session_hash` | `bytea` | no |  |
| `agent_hash` | `bytea` | no |  |
| `inspect` | `text` | yes |  |
| `next` | `text` | no | `'/'::text` |
| `expires_at` | `timestamp with time zone` | no |  |

- `PRIMARY KEY (hash)`
- `FOREIGN KEY (session_hash) REFERENCES sessions(id_hash) ON UPDATE CASCADE ON DELETE CASCADE`
- `FOREIGN KEY (site_id) REFERENCES sites(id) ON DELETE CASCADE`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`

### Table `site_versions`

Published snapshot versions.

| Column | Type | Null | Default |
|---|---|---|---|
| `site_id` | `uuid` | no |  |
| `number` | `integer` | no |  |
| `files` | `integer` | no |  |
| `bytes` | `bigint` | no |  |
| `manifest` | `jsonb` | no |  |
| `created_by` | `uuid` | yes |  |
| `created_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (site_id, number)`
- `FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (site_id) REFERENCES sites(id) ON DELETE CASCADE`

### Table `site_viewers`

Who visited a site.

| Column | Type | Null | Default |
|---|---|---|---|
| `site_id` | `uuid` | no |  |
| `user_id` | `uuid` | no |  |
| `first_seen` | `timestamp with time zone` | no |  |
| `last_seen` | `timestamp with time zone` | no |  |
| `requests` | `bigint` | no | `0` |
| `unsummed` | `bigint` | no | `0` |

- `PRIMARY KEY (site_id, user_id)`
- `FOREIGN KEY (site_id) REFERENCES sites(id) ON DELETE CASCADE`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`

### Table `sites`

Hosted sites.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `igloo_id` | `uuid` | no |  |
| `owner_id` | `uuid` | no |  |
| `name` | `text` | no |  |
| `type` | `text` | no |  |
| `port` | `integer` | yes |  |
| `folder` | `text` | yes |  |
| `relay_port` | `integer` | yes |  |
| `static_port` | `integer` | yes |  |
| `process_json` | `jsonb` | yes |  |
| `exposure` | `text` | no | `'private'::text` |
| `audience_json` | `jsonb` | no | `'{"users": [], "groups": []}'::jsonb` |
| `expires_at` | `timestamp with time zone` | yes |  |
| `keep_awake` | `boolean` | no | `false` |
| `wake_on_request` | `boolean` | no | `false` |
| `health_path` | `text` | no | `'/'::text` |
| `pass_identity` | `boolean` | no | `false` |
| `allow_embed` | `boolean` | no | `false` |
| `csp_sources` | `jsonb` | no | `'[]'::jsonb` |
| `state` | `text` | no | `'starting'::text` |
| `state_reason` | `text` | no | `''::text` |
| `health_failures` | `integer` | no | `0` |
| `live_version` | `integer` | yes |  |
| `warned_at` | `timestamp with time zone` | yes |  |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `updated_at` | `timestamp with time zone` | no | `now()` |
| `ended_at` | `timestamp with time zone` | yes |  |
| `include_collaborators` | `boolean` | no | `false` |
| `index_file` | `text` | no | `'index.html'::text` |
| `spa_fallback` | `boolean` | no | `true` |
| `was_paused` | `boolean` | no | `false` |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (igloo_id) REFERENCES igloos(id) ON DELETE CASCADE`
- `FOREIGN KEY (owner_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `sites_igloo`: `(igloo_id) WHERE (ended_at IS NULL)`
- Index `sites_owner`: `(owner_id) WHERE (ended_at IS NULL)`
- Unique index `sites_name`: `(name) WHERE (ended_at IS NULL)`
- Unique index `sites_relay_port`: `(igloo_id, relay_port) WHERE (ended_at IS NULL)`
- Unique index `sites_static_port`: `(igloo_id, static_port) WHERE (ended_at IS NULL)`

### Table `ssh_keys`

SSH keys for the person's own editor.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `user_id` | `uuid` | no |  |
| `label` | `text` | no |  |
| `public_key` | `text` | no |  |
| `fingerprint` | `text` | no |  |
| `created_at` | `timestamp with time zone` | no |  |
| `expires_at` | `timestamp with time zone` | no |  |
| `last_used_at` | `timestamp with time zone` | yes |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `ssh_keys_user_id`: `(user_id)`
- Unique index `ssh_keys_fingerprint_key`: `(fingerprint)`

### Table `status_days`

How long each component was up on each day.

| Column | Type | Null | Default |
|---|---|---|---|
| `day` | `date` | no |  |
| `component` | `text` | no |  |
| `name` | `text` | no |  |
| `minutes` | `integer` | no | `0` |
| `degraded` | `integer` | no | `0` |
| `outage` | `integer` | no | `0` |
| `maintenance` | `integer` | no | `0` |

- `PRIMARY KEY (day, component)`

### Table `status_incident_updates`

Status page updates.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `bigint` | no |  |
| `incident_id` | `uuid` | no |  |
| `body` | `text` | no |  |
| `created_by` | `uuid` | yes |  |
| `created_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (incident_id) REFERENCES status_incidents(id) ON DELETE CASCADE`
- Index `status_incident_updates_incident`: `(incident_id, created_at)`

### Table `status_incidents`

Status page incidents.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `kind` | `text` | no |  |
| `title` | `text` | no |  |
| `body` | `text` | no | `''::text` |
| `components` | `text[]` | no | `'{}'::text[]` |
| `impact` | `text` | no | `'degraded'::text` |
| `starts_at` | `timestamp with time zone` | no |  |
| `ends_at` | `timestamp with time zone` | yes |  |
| `resolved_at` | `timestamp with time zone` | yes |  |
| `created_by` | `uuid` | yes |  |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `updated_at` | `timestamp with time zone` | no | `now()` |
| `version` | `integer` | no | `1` |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL`
- Index `status_incidents_starts`: `(starts_at DESC)`

### Table `status_overrides`

Status overrides.

| Column | Type | Null | Default |
|---|---|---|---|
| `component` | `text` | no |  |
| `state` | `text` | no |  |
| `message` | `text` | no | `''::text` |
| `expires_at` | `timestamp with time zone` | yes |  |
| `set_by` | `uuid` | yes |  |
| `set_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (component)`
- `FOREIGN KEY (set_by) REFERENCES users(id) ON DELETE SET NULL`

### Table `storage_checks`

Which storages and folders were found encrypted at rest.

| Column | Type | Null | Default |
|---|---|---|---|
| `node` | `text` | no |  |
| `kind` | `text` | no |  |
| `name` | `text` | no |  |
| `type` | `text` | no | `''::text` |
| `marker` | `text` | no | `''::text` |
| `encrypted` | `boolean` | no |  |
| `cipher` | `text` | no | `''::text` |
| `keys_loaded` | `boolean` | no |  |
| `detail` | `text` | no | `''::text` |
| `source` | `text` | no |  |
| `checked_at` | `timestamp with time zone` | no |  |

- `PRIMARY KEY (node, kind, name)`

### Table `support_sessions`

Support access to an igloo.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `igloo_id` | `uuid` | no |  |
| `user_id` | `uuid` | no |  |
| `level` | `text` | no |  |
| `reason` | `text` | no |  |
| `security_investigation` | `boolean` | no |  |
| `created_at` | `timestamp with time zone` | no |  |
| `expires_at` | `timestamp with time zone` | no |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (igloo_id) REFERENCES igloos(id) ON DELETE CASCADE`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `support_sessions_user`: `(user_id)`
- Unique index `support_sessions_igloo_id_user_id_level_key`: `(igloo_id, user_id, level)`

### Table `team_template_groups`

Which groups each team template is shared with.

| Column | Type | Null | Default |
|---|---|---|---|
| `template_id` | `text` | no |  |
| `group_id` | `uuid` | no |  |

- `PRIMARY KEY (template_id, group_id)`
- `FOREIGN KEY (group_id) REFERENCES groups(id) ON DELETE CASCADE`
- Index `team_template_groups_group`: `(group_id)`

### Table `template_publish_groups`

The group owners' answers.

| Column | Type | Null | Default |
|---|---|---|---|
| `publish_id` | `uuid` | no |  |
| `group_id` | `uuid` | no |  |
| `decision` | `text` | no | `''::text` |
| `decided_by` | `uuid` | yes |  |
| `decided_at` | `timestamp with time zone` | yes |  |
| `reason` | `text` | no | `''::text` |

- `PRIMARY KEY (publish_id, group_id)`
- `FOREIGN KEY (decided_by) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (group_id) REFERENCES groups(id) ON DELETE CASCADE`
- `FOREIGN KEY (publish_id) REFERENCES template_publishes(id) ON DELETE CASCADE`
- Index `template_publish_groups_group`: `(group_id)`

### Table `template_publishes`

Team templates being made from an igloo.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `requested_by` | `uuid` | no |  |
| `igloo_id` | `uuid` | yes |  |
| `igloo_name` | `text` | no |  |
| `template_id` | `text` | no |  |
| `next_version` | `boolean` | no |  |
| `version` | `text` | no | `''::text` |
| `name` | `text` | no |  |
| `description` | `text` | no | `''::text` |
| `version_note` | `text` | no | `''::text` |
| `keep_work` | `boolean` | no |  |
| `owner_group_id` | `uuid` | yes |  |
| `based_on_template_id` | `text` | no |  |
| `based_on_version` | `text` | no |  |
| `mode` | `text` | no |  |
| `status` | `text` | no | `'queued'::text` |
| `status_at` | `timestamp with time zone` | no | `now()` |
| `detail` | `text` | no | `''::text` |
| `ended_at` | `timestamp with time zone` | yes |  |
| `tries` | `smallint` | no | `0` |
| `node` | `text` | no | `''::text` |
| `copy_vmid` | `integer` | yes |  |
| `ip` | `inet` | yes |  |
| `mac` | `macaddr` | yes |  |
| `booted_at` | `timestamp with time zone` | yes |  |
| `cert_fingerprint` | `text` | no | `''::text` |
| `control_sealed` | `bytea` | yes |  |
| `template_vmid` | `integer` | yes |  |
| `enrol_key_hash` | `bytea` | yes |  |
| `disk_gb` | `integer` | no | `0` |
| `clean_json` | `jsonb` | yes |  |
| `manifest_json` | `jsonb` | yes |  |
| `sbom_json` | `jsonb` | yes |  |
| `vuln_summary_json` | `jsonb` | yes |  |
| `scan_problem` | `text` | no | `''::text` |
| `scanned_at` | `timestamp with time zone` | yes |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (igloo_id) REFERENCES igloos(id) ON DELETE SET NULL`
- `FOREIGN KEY (owner_group_id) REFERENCES groups(id) ON DELETE SET NULL`
- `FOREIGN KEY (requested_by) REFERENCES users(id) ON DELETE CASCADE`
- Index `template_publishes_by`: `(requested_by)`
- Index `template_publishes_open`: `(status, created_at) WHERE (ended_at IS NULL)`
- Index `template_publishes_template`: `(template_id)`
- Unique index `template_publishes_igloo`: `(igloo_id) WHERE (ended_at IS NULL)`

### Table `templates`

What igloos are made from.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `text` | no |  |
| `version` | `text` | no |  |
| `name` | `text` | no |  |
| `description` | `text` | no | `''::text` |
| `flavour` | `text` | no |  |
| `build_id` | `text` | no | `''::text` |
| `status` | `text` | no | `'current'::text` |
| `vmid` | `integer` | no |  |
| `built_at` | `timestamp with time zone` | no | `now()` |
| `agent_version` | `text` | no | `''::text` |
| `package_manifest_json` | `jsonb` | no | `'{}'::jsonb` |
| `sbom_ref` | `text` | no | `''::text` |
| `vuln_summary_json` | `jsonb` | no | `'{}'::jsonb` |
| `scanned_at` | `timestamp with time zone` | yes |  |
| `min_role` | `text` | no | `''::text` |
| `enrol_key_hash` | `bytea` | yes |  |
| `blocked_at` | `timestamp with time zone` | yes |  |
| `node_labels` | `text[]` | no | `'{}'::text[]` |
| `sbom_json` | `jsonb` | yes |  |
| `apps` | `text[]` | no | `'{vscode}'::text[]` |
| `scope` | `text` | no | `'official'::text` |
| `owner_group_id` | `uuid` | yes |  |
| `author_id` | `uuid` | yes |  |
| `author_groups` | `uuid[]` | no | `'{}'::uuid[]` |
| `based_on_template_id` | `text` | no | `''::text` |
| `based_on_version` | `text` | no | `''::text` |
| `version_note` | `text` | no | `''::text` |
| `status_note` | `text` | no | `''::text` |
| `disk_gb` | `integer` | no | `0` |
| `deleted_at` | `timestamp with time zone` | yes |  |
| `container_gone_at` | `timestamp with time zone` | yes |  |
| `rescanned_at` | `timestamp with time zone` | yes |  |
| `kind` | `text` | no | `'lxc'::text` |
| `gpu_driver` | `text` | no | `''::text` |

- `PRIMARY KEY (id, version)`
- `FOREIGN KEY (author_id) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (owner_group_id) REFERENCES groups(id) ON DELETE SET NULL`
- Index `templates_author`: `(author_id) WHERE (scope = 'team'::text)`
- Index `templates_owner_group`: `(owner_group_id) WHERE (scope = 'team'::text)`

### Table `ticket_integrations`

The connections to ServiceNow and Jira, with the names of their secrets.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `text` | no |  |
| `name` | `text` | no |  |
| `provider` | `text` | no |  |
| `base_url` | `text` | no |  |
| `auth` | `text` | no |  |
| `username` | `text` | no | `''::text` |
| `cloud_id` | `text` | no | `''::text` |
| `secret_ref` | `text` | no |  |
| `webhook_secret_ref` | `text` | no | `''::text` |
| `webhook_ips` | `cidr[]` | no | `'{}'::cidr[]` |
| `enabled` | `boolean` | no |  |
| `version` | `integer` | no | `1` |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `updated_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`
- Unique index `ticket_integrations_name`: `(lower(name))`

### Table `ticket_links`

The tickets of requests in ServiceNow or Jira.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `object_type` | `text` | no |  |
| `object_id` | `uuid` | no |  |
| `connection_id` | `text` | no |  |
| `provider` | `text` | no |  |
| `target` | `text` | no | `''::text` |
| `ticket_id` | `text` | no | `''::text` |
| `number` | `text` | no | `''::text` |
| `url` | `text` | no | `''::text` |
| `state` | `text` | no | `''::text` |
| `synced_at` | `timestamp with time zone` | yes |  |
| `attached` | `boolean` | no | `false` |
| `comment` | `text` | no | `''::text` |
| `closing` | `boolean` | no | `false` |
| `decision` | `text` | no | `''::text` |
| `decider_id` | `uuid` | yes |  |
| `decided_by` | `text` | no | `''::text` |
| `refused` | `text` | no | `''::text` |
| `problem` | `text` | no | `''::text` |
| `tries` | `integer` | no | `0` |
| `next_at` | `timestamp with time zone` | no | `now()` |
| `last_error` | `text` | no | `''::text` |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `done_at` | `timestamp with time zone` | yes |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (connection_id) REFERENCES ticket_integrations(id)`
- `FOREIGN KEY (decider_id) REFERENCES users(id) ON DELETE SET NULL`
- Index `ticket_links_decider`: `(decider_id) WHERE (decider_id IS NOT NULL)`
- Index `ticket_links_due`: `(connection_id, next_at) WHERE (done_at IS NULL)`
- Index `ticket_links_ticket`: `(connection_id, ticket_id) WHERE (done_at IS NULL)`
- Unique index `ticket_links_object_type_object_id_key`: `(object_type, object_id)`

### Table `ticket_mappings`

What each kind of request becomes in a ticketing tool.

| Column | Type | Null | Default |
|---|---|---|---|
| `kind` | `text` | no |  |
| `create_ticket` | `boolean` | no |  |
| `integration_id` | `text` | no |  |
| `target` | `text` | no |  |
| `category` | `text` | no | `''::text` |
| `fields` | `jsonb` | no |  |
| `approval_source` | `text` | no | `'iglu'::text` |
| `state_field` | `text` | no | `''::text` |
| `approved_states` | `text[]` | no | `'{}'::text[]` |
| `rejected_states` | `text[]` | no | `'{}'::text[]` |
| `closed_state` | `text` | no | `''::text` |
| `close_fields` | `jsonb` | no | `'{}'::jsonb` |
| `version` | `integer` | no | `1` |
| `updated_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (kind)`
- `FOREIGN KEY (integration_id) REFERENCES ticket_integrations(id)`
- Index `ticket_mappings_integration`: `(integration_id)`

### Table `training_due`

Required training.

| Column | Type | Null | Default |
|---|---|---|---|
| `user_id` | `uuid` | no |  |
| `tutorial_id` | `text` | no |  |
| `due_at` | `timestamp with time zone` | no |  |
| `created_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (user_id, tutorial_id)`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`

### Table `transfer_offers`

Offers to hand an igloo to someone else.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `igloo_id` | `uuid` | no |  |
| `from_user_id` | `uuid` | no |  |
| `to_user_id` | `uuid` | no |  |
| `offered_by` | `uuid` | no |  |
| `message` | `text` | no | `''::text` |
| `status` | `text` | no | `'open'::text` |
| `problem` | `text` | no | `''::text` |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `expires_at` | `timestamp with time zone` | no |  |
| `decided_at` | `timestamp with time zone` | yes |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (from_user_id) REFERENCES users(id) ON DELETE CASCADE`
- `FOREIGN KEY (igloo_id) REFERENCES igloos(id) ON DELETE CASCADE`
- `FOREIGN KEY (offered_by) REFERENCES users(id) ON DELETE CASCADE`
- `FOREIGN KEY (to_user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `transfer_offers_by`: `(offered_by)`
- Index `transfer_offers_from`: `(from_user_id)`
- Index `transfer_offers_igloo`: `(igloo_id)`
- Index `transfer_offers_to`: `(to_user_id)`
- Unique index `transfer_offers_open`: `(igloo_id) WHERE (status = 'open'::text)`

### Table `tunnels`

Connections into igloos from the person's computer: the iglu command's tunnels, SSH and Windows desktops.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `user_id` | `uuid` | no |  |
| `igloo_id` | `uuid` | no |  |
| `token_id` | `uuid` | yes |  |
| `site_id` | `uuid` | yes |  |
| `port` | `integer` | yes |  |
| `opened_at` | `timestamp with time zone` | no |  |
| `seen_at` | `timestamp with time zone` | no |  |
| `closed_at` | `timestamp with time zone` | yes |  |
| `close_reason` | `text` | no | `''::text` |
| `bytes_in` | `bigint` | no | `0` |
| `bytes_out` | `bigint` | no | `0` |
| `killed_at` | `timestamp with time zone` | yes |  |
| `kind` | `text` | no | `'tunnel'::text` |
| `ssh_key_id` | `uuid` | yes |  |
| `gateway_id` | `text` | no | `''::text` |
| `joined_id` | `uuid` | yes |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (site_id) REFERENCES sites(id) ON DELETE SET NULL`
- `FOREIGN KEY (ssh_key_id) REFERENCES ssh_keys(id) ON DELETE SET NULL`
- `FOREIGN KEY (token_id) REFERENCES cli_tokens(id) ON DELETE SET NULL`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `tunnels_opened_at`: `(opened_at)`
- Index `tunnels_open`: `(igloo_id) WHERE (closed_at IS NULL)`
- Index `tunnels_user_id`: `(user_id)`

### Table `tutorial_images`

Pictures in custom tutorials.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `text` | no |  |
| `content_type` | `text` | no |  |
| `data` | `bytea` | no |  |
| `created_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (id)`

### Table `tutorial_progress`

Tutorial progress and training records.

| Column | Type | Null | Default |
|---|---|---|---|
| `user_id` | `uuid` | no |  |
| `tutorial_id` | `text` | no |  |
| `version` | `integer` | no |  |
| `status` | `text` | no | `'in_progress'::text` |
| `step` | `integer` | no | `0` |
| `answers` | `jsonb` | no | `'{}'::jsonb` |
| `score` | `integer` | yes |  |
| `passed_version` | `integer` | yes |  |
| `passed_at` | `timestamp with time zone` | yes |  |
| `started_at` | `timestamp with time zone` | no | `now()` |
| `updated_at` | `timestamp with time zone` | no | `now()` |
| `completed_at` | `timestamp with time zone` | yes |  |

- `PRIMARY KEY (user_id, tutorial_id)`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`

### Table `upgrade_checks`

What the next release of Iglu would change here.

| Column | Type | Null | Default |
|---|---|---|---|
| `version` | `text` | no |  |
| `report_json` | `jsonb` | no |  |
| `checked_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (version)`

### Table `upgrades`

Each server's upgrades, and the release it ran before.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `bigint` | no |  |
| `host` | `text` | no |  |
| `from_version` | `text` | no |  |
| `version` | `text` | no |  |
| `state` | `text` | no | `'preparing'::text` |
| `detail` | `text` | no | `''::text` |
| `bundle_asked_at` | `timestamp with time zone` | yes |  |
| `started_at` | `timestamp with time zone` | no | `now()` |
| `ended_at` | `timestamp with time zone` | yes |  |

- `PRIMARY KEY (id)`

### Table `usage_hourly`

Metering, chargeback and budgets.

| Column | Type | Null | Default |
|---|---|---|---|
| `igloo_id` | `uuid` | no |  |
| `hour` | `timestamp with time zone` | no |  |
| `user_id` | `uuid` | yes |  |
| `billing_group_id` | `uuid` | yes |  |
| `cost_centre` | `text` | no |  |
| `igloo_name` | `text` | no |  |
| `template_id` | `text` | no |  |
| `cpu_core_hours_alloc` | `double precision` | no |  |
| `cpu_core_hours_used` | `double precision` | no |  |
| `mem_gb_hours_alloc` | `double precision` | no |  |
| `mem_gb_hours_used` | `double precision` | no |  |
| `disk_gb_hours_rootfs` | `double precision` | no |  |
| `disk_gb_hours_snapshots` | `double precision` | no |  |
| `disk_gb_hours_archive` | `double precision` | no |  |
| `disk_gb_hours_backup` | `double precision` | no |  |
| `disk_gb_hours_published` | `double precision` | no |  |
| `egress_gb` | `double precision` | no |  |
| `data_gb` | `double precision` | no |  |
| `ai_requests_json` | `jsonb` | no | `'{}'::jsonb` |
| `ai_gb` | `double precision` | no |  |
| `site_requests` | `bigint` | no |  |
| `site_gb` | `double precision` | no |  |
| `job_hours` | `double precision` | no |  |
| `gpu_hours_json` | `jsonb` | no | `'{}'::jsonb` |
| `windows_vm_hours` | `double precision` | no |  |

- `PRIMARY KEY (igloo_id, hour)`
- Index `usage_hourly_group`: `(billing_group_id, hour)`
- Index `usage_hourly_hour`: `(hour)`
- Index `usage_hourly_user`: `(user_id, hour)`

### Table `usage_rates`

What usage costs, by date.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `uuidv7()` |
| `effective_from` | `timestamp with time zone` | no |  |
| `currency` | `text` | no |  |
| `basis` | `text` | no |  |
| `per_vcpu_hour_running` | `double precision` | no |  |
| `per_gb_ram_hour_running` | `double precision` | no |  |
| `per_gb_day_disk` | `double precision` | no |  |
| `per_gb_day_snapshot` | `double precision` | no |  |
| `per_gb_day_archive` | `double precision` | no |  |
| `per_gb_day_backup` | `double precision` | no |  |
| `per_gb_egress` | `double precision` | no |  |
| `per_windows_vm_hour` | `double precision` | no |  |
| `per_ai_request_json` | `jsonb` | no |  |
| `per_gpu_hour_json` | `jsonb` | no |  |
| `created_by` | `uuid` | yes |  |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `change_request_id` | `uuid` | yes |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (change_request_id) REFERENCES change_requests(id) ON DELETE SET NULL`
- `FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL`
- Unique index `usage_rates_effective_from_key`: `(effective_from)`

### Table `usage_samples`

Metering.

| Column | Type | Null | Default |
|---|---|---|---|
| `igloo_id` | `uuid` | no |  |
| `minute` | `timestamp with time zone` | no |  |
| `user_id` | `uuid` | yes |  |
| `billing_group_id` | `uuid` | yes |  |
| `cost_centre` | `text` | no |  |
| `igloo_name` | `text` | no |  |
| `template_id` | `text` | no |  |
| `status` | `text` | no |  |
| `running` | `boolean` | no |  |
| `cores` | `integer` | no |  |
| `memory_mb` | `integer` | no |  |
| `disk_gb` | `integer` | no |  |
| `cpu_used` | `real` | no | `0` |
| `memory_used_mb` | `integer` | no | `0` |
| `save_points_bytes` | `bigint` | no | `0` |
| `archive_bytes` | `bigint` | no | `0` |
| `backups_bytes` | `bigint` | no | `0` |
| `published_bytes` | `bigint` | no | `0` |
| `gpu_model` | `text` | no | `''::text` |
| `gpus` | `integer` | no | `0` |
| `windows` | `boolean` | no | `false` |
| `gpu_used` | `real` | yes |  |
| `gpu_memory_used` | `real` | yes |  |

- `PRIMARY KEY (igloo_id, minute)`
- Index `usage_samples_minute`: `(minute)`

### Table `user_data_keys`

Encrypts the person's audit fields.

| Column | Type | Null | Default |
|---|---|---|---|
| `user_id` | `uuid` | no |  |
| `key_enc` | `bytea` | no |  |
| `created_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (user_id)`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`

### Table `user_dotfiles`

Dotfiles for new igloos.

| Column | Type | Null | Default |
|---|---|---|---|
| `user_id` | `uuid` | no |  |
| `provider` | `text` | no |  |
| `repo` | `text` | no |  |
| `script` | `text` | no |  |
| `updated_at` | `timestamp with time zone` | no |  |

- `PRIMARY KEY (user_id)`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`

### Table `user_overrides`

Per-person setting overrides.

| Column | Type | Null | Default |
|---|---|---|---|
| `user_id` | `uuid` | no |  |
| `fields` | `jsonb` | no |  |
| `reason` | `text` | no |  |
| `expires_at` | `timestamp with time zone` | yes |  |
| `version` | `integer` | no | `1` |
| `updated_by` | `uuid` | yes |  |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `updated_at` | `timestamp with time zone` | no | `now()` |

- `PRIMARY KEY (user_id)`
- `FOREIGN KEY (updated_by) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`

### Table `user_settings_sync`

The person's editor settings for new igloos.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no |  |
| `user_id` | `uuid` | no |  |
| `files_enc` | `bytea` | no |  |
| `extensions_json` | `jsonb` | no |  |
| `hash` | `text` | no |  |
| `updated_at` | `timestamp with time zone` | no |  |
| `source_igloo_id` | `uuid` | yes |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (source_igloo_id) REFERENCES igloos(id) ON DELETE SET NULL`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `user_settings_sync_source_igloo_id`: `(source_igloo_id)`
- Index `user_settings_sync_user_id`: `(user_id, updated_at DESC)`

### Table `users`

People.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `uuid` | no | `gen_random_uuid()` |
| `display_name` | `text` | no |  |
| `email` | `text` | yes |  |
| `status` | `text` | no | `'active'::text` |
| `created_at` | `timestamp with time zone` | no | `now()` |
| `last_login_at` | `timestamp with time zone` | yes |  |
| `suspended_reason` | `text` | yes |  |
| `department` | `text` | yes |  |
| `job_title` | `text` | yes |  |
| `cost_centre` | `text` | yes |  |
| `manager_user_id` | `uuid` | yes |  |
| `suspended_at` | `timestamp with time zone` | yes |  |
| `merged_into` | `uuid` | yes |  |
| `persona` | `text` | yes |  |

- `PRIMARY KEY (id)`
- `FOREIGN KEY (manager_user_id) REFERENCES users(id) ON DELETE SET NULL`
- `FOREIGN KEY (merged_into) REFERENCES users(id) ON DELETE SET NULL`

### Table `vm_credentials`

Signing in to a Windows igloo's desktop.

| Column | Type | Null | Default |
|---|---|---|---|
| `igloo_id` | `uuid` | no |  |
| `secret_enc` | `bytea` | no |  |
| `cert_sha256` | `text` | no |  |
| `rotated_at` | `timestamp with time zone` | no |  |

- `PRIMARY KEY (igloo_id)`
- `FOREIGN KEY (igloo_id) REFERENCES igloos(id) ON DELETE CASCADE`

### Table `workspace_session_ends`

Ended workspace sessions on their way to the audit log.

| Column | Type | Null | Default |
|---|---|---|---|
| `id` | `bigint` | no |  |
| `user_id` | `uuid` | no |  |
| `igloo_id` | `uuid` | no |  |
| `app` | `text` | no |  |
| `started_at` | `timestamp with time zone` | no |  |
| `expires_at` | `timestamp with time zone` | no |  |
| `ended_at` | `timestamp with time zone` | no | `now()` |
| `client_ip` | `text` | no |  |
| `user_agent` | `text` | no |  |
| `reason` | `text` | no |  |

- `PRIMARY KEY (id)`

### Table `workspace_sessions`

Open workspace sessions.

| Column | Type | Null | Default |
|---|---|---|---|
| `hash` | `bytea` | no |  |
| `user_id` | `uuid` | no |  |
| `session_hash` | `bytea` | no |  |
| `igloo_id` | `uuid` | no |  |
| `expires_at` | `timestamp with time zone` | no |  |
| `app` | `text` | no | `'vscode'::text` |
| `started_at` | `timestamp with time zone` | no | `now()` |
| `client_ip` | `text` | no | `''::text` |
| `user_agent` | `text` | no | `''::text` |
| `ended_at` | `timestamp with time zone` | yes |  |

- `PRIMARY KEY (hash)`
- `FOREIGN KEY (igloo_id) REFERENCES igloos(id) ON DELETE CASCADE`
- `FOREIGN KEY (session_hash) REFERENCES sessions(id_hash) ON UPDATE CASCADE ON DELETE CASCADE`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- Index `workspace_sessions_expires_at`: `(expires_at)`

### Table `workspace_tickets`

Workspace sign-in tickets.

| Column | Type | Null | Default |
|---|---|---|---|
| `hash` | `bytea` | no |  |
| `user_id` | `uuid` | no |  |
| `session_hash` | `bytea` | no |  |
| `igloo_id` | `uuid` | no |  |
| `agent_hash` | `bytea` | no |  |
| `expires_at` | `timestamp with time zone` | no |  |
| `app` | `text` | no | `'vscode'::text` |

- `PRIMARY KEY (hash)`
- `FOREIGN KEY (igloo_id) REFERENCES igloos(id) ON DELETE CASCADE`
- `FOREIGN KEY (session_hash) REFERENCES sessions(id_hash) ON UPDATE CASCADE ON DELETE CASCADE`
- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
