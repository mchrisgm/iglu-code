# Data model

Every table Iglu creates, with its columns, indexes and foreign keys (spec §27). The
schema is defined by the migrations in [`migrations/`](../migrations), which are
embedded in the server and applied on startup. This page grows with each migration.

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
| `provider` | `text` | no | `microsoft` or `github`. |
| `subject` | `text` | no | The provider's permanent id: the Entra object id or the numeric GitHub user id. |
| `user_id` | `uuid` | no | Foreign key to `users`, deleted with the user. |
| `login` | `text` | no | The current sign-in name, refreshed on each sign-in. For display only. |
| `status` | `text` | no | `active`, or `disabled` once its provider no longer vouches for it. A verified sign-in with the account makes it `active` again. |
| `linked_at` | `timestamptz` | no | Defaults to `now()`. |
| `token_checked_at` | `timestamptz` | yes | When the provider was last asked about the account (a sign-in counts). The refresh task takes accounts not asked for 15 minutes. |
| `refresh_token` | `bytea` | yes | The provider's refresh token, encrypted with the keyring (AES-256-GCM, key ID first) and bound to this row's `provider` and `subject`. Replaced at each sign-in that brings one. Never returned by the API. |

Primary key `(provider, subject)`, so an account belongs to one user only. Unique index
on `(user_id, provider)`, so a user has at most one account of each provider. Index on
`user_id`.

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
| `auth_provider` | `text` | no | The provider this session signed in with: `microsoft`, `github` or `breakglass`. |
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
| `principal_type` | `text` | no | `user`, `iglu_group` or `entra_group`. |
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
| `provider` | `text` | no | `microsoft` or `github`. |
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
| `auth_provider` | `text` | no | `microsoft`, `github`, `breakglass` or empty. |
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
spec §13.4, D-224; `sites_json`, its hosted sites, since `00541`): imported from a bundle or a settings file, never built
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
| `team_templates` | `integer` | yes | Stored now; counted once team templates are. |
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
| `gpus` | `integer` | no | GPUs the node has, 0 to 64, as an admin entered it. |
| `storage_ids` | `text[]` | no | The Proxmox storages on the node, from each sample. |
| `shared_storage_ids` | `text[]` | no | Of those, the ones Proxmox marks shared: an igloo on one moves without copying its disk. |
| `template_vmids` | `integer[]` | no | The templates on the node: where a new igloo is cloned before any move. |
| `last_seen` | `timestamptz` | yes | The last sample that found the node online. |
| `drain_at` | `timestamptz` | yes | While draining (migration `00118`, §15.3, D-248): when running igloos start moving, 10 minutes after their owners were told, or at once when urgent. |
| `drain_note` | `text` | no | While draining or recovering: why the next igloo could not move, such as no node with room; at most 500 characters. |
| `recover_at` | `timestamptz` | yes | When an admin confirmed this failed node powered off and started recovering its igloos (D-251); cleared once none is left or the node is back. |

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