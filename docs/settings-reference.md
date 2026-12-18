# Settings reference

<!-- Generated from internal/registry by `make generate`. Do not edit. -->

Every setting in Iglu's registry, by category in the order of Admin → Settings.
Values set in the environment before Iglu can read its database (bootstrap values)
are listed in the README instead.

Some settings name an environment variable under "First-start value from". It
sets the value only when nothing is stored yet; after that the stored value wins.

## Identity & sessions

### `identity.login_providers`

Sign-in providers. Which providers people may sign in with. A provider is offered only if it is listed here and has been configured.

| | |
|---|---|
| Type | list of enum (microsoft, github) |
| Default | `["microsoft","github"]` |
| Subcategory | Login providers |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `LOGIN_PROVIDERS` environment variable |

### `identity.entra_tenant_id`

Microsoft tenant ID. The directory (tenant) ID of the firm's Microsoft Entra tenant. Only accounts from this tenant can sign in with Microsoft. Leave empty to keep Microsoft sign-in off.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Login providers |
| Scopes | global |
| Control | hard |
| Restart needed | server |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `ENTRA_TENANT_ID` environment variable |

### `identity.entra_client_id`

Microsoft application (client) ID. The application (client) ID of Iglu's app registration in Microsoft Entra. Its client secret is set in the environment as IGLU_ENTRA_CLIENT_SECRET.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Login providers |
| Scopes | global |
| Control | hard |
| Restart needed | server |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `ENTRA_CLIENT_ID` environment variable |

### `identity.github_client_id`

GitHub App client ID. The client ID of the firm's GitHub App (not its app ID). Its client secret is set in the environment as IGLU_GITHUB_CLIENT_SECRET. Leave empty to keep GitHub sign-in off.

| | |
|---|---|
| Type | string |
| Default | `""` |
| Subcategory | Login providers |
| Scopes | global |
| Control | hard |
| Restart needed | server |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `GITHUB_CLIENT_ID` environment variable |

### `identity.github_orgs`

GitHub organisations. The firm's GitHub organisations. Only an active member of at least one of them can sign in with GitHub, checked at every sign-in. With none listed, GitHub sign-in is off.

| | |
|---|---|
| Type | list of string |
| Default | `[]` |
| Subcategory | Login providers |
| Scopes | global |
| Control | hard |
| Restart needed | server |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `GITHUB_ORGS` environment variable |

### `identity.session_lifetime`

Session lifetime. How long after signing in a session ends, however active it is. The person then signs in again. A lower value also shortens sessions that already exist.

| | |
|---|---|
| Type | duration, min 300, max 604800 |
| Default | `"8h"` |
| Subcategory | Sessions |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `identity.session_idle_timeout`

Session idle timeout. How long a session may go unused before it ends. Applies to sessions that already exist as soon as it is changed.

| | |
|---|---|
| Type | duration, min 60, max 86400 |
| Default | `"30m"` |
| Subcategory | Sessions |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `identity.step_up_window`

Step-up window. How long after signing in an admin can change things. After that, Iglu asks them to sign in again before the change goes through. Reading is not affected.

| | |
|---|---|
| Type | duration, min 60, max 3600 |
| Default | `"10m"` |
| Subcategory | Sessions |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

## Admins & roles

### `admins.admin_upn_pattern`

Admin account rule. A regular expression, such as ^adm-.*@firm\.com$. When set, roles count only for a Microsoft account whose sign-in name (UPN) matches it, whatever its letter case, so admins use a separate privileged account for administration. Roles assigned to other accounts stay in place but are inactive. Leave empty to let roles count for every account.

| | |
|---|---|
| Type | regex |
| Default | `""` |
| Subcategory | Admin accounts |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `ADMIN_UPN_PATTERN` environment variable |

### `admins.admin_session_hours`

Admin session length. How many hours after signing in a session that holds a role ends, however active it is. Such a session also ends after 15 minutes without use. The general session lifetime and idle timeout still apply where they are shorter. A change applies to sessions that already exist.

| | |
|---|---|
| Type | int, min 1, max 24 |
| Default | `4` |
| Subcategory | Admin sessions |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `ADMIN_SESSION_HOURS` environment variable |

### `admins.min_admins`

Minimum number of admins. How many people must hold the admin role at all times. Iglu refuses to take the role away from someone when fewer would be left. People who cannot use the role do not count: suspended people, accounts outside the admin account rule, and roles that are scoped, expired or eligible (switched on only for a few hours at a time).

| | |
|---|---|
| Type | int, min 1, max 20 |
| Default | `2` |
| Subcategory | Admin accounts |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `MIN_ADMINS` environment variable |

### `admins.activation_max_hours`

Longest activation of an eligible role. How many hours an eligible role can stay switched on after its holder activates it. An admin who gives an eligible role can choose fewer hours for it, never more. Lowering this also shortens what existing eligible roles allow; an activation that is already running keeps its end time.

| | |
|---|---|
| Type | int, min 1, max 24 |
| Default | `4` |
| Subcategory | Eligible roles |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

## Igloos & resources

### `igloos.max_igloos`

Igloos per person. How many igloos a person may have, running and saved together.

| | |
|---|---|
| Type | int, min 0 |
| Default | `0` |
| Subcategory | Counts |
| Scopes | global, policy, user_override |
| Policy merge | max |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `igloos.max_running_igloos`

Running igloos per person. How many of a person's igloos may run at the same time.

| | |
|---|---|
| Type | int, min 0 |
| Default | `0` |
| Subcategory | Counts |
| Scopes | global, policy, user_override |
| Policy merge | max |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `igloos.max_pr_igloos`

Pull request igloos per person. How many igloos a person may have for reviewing pull requests, on top of their other igloos.

| | |
|---|---|
| Type | int, min 0 |
| Default | `0` |
| Subcategory | Counts |
| Scopes | global, policy, user_override |
| Policy merge | max |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `igloos.cores`

Cores per igloo. The most CPU cores one igloo may have.

| | |
|---|---|
| Type | int, min 0 |
| Default | `0` |
| Subcategory | Size |
| Scopes | global, policy, user_override, igloo |
| Policy merge | max |
| Control | hard |
| Restart needed | igloo |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `igloos.memory_mb`

Memory per igloo. The most memory one igloo may have.

| | |
|---|---|
| Type | int, min 0, in MB |
| Default | `0` |
| Subcategory | Size |
| Scopes | global, policy, user_override, igloo |
| Policy merge | max |
| Control | hard |
| Restart needed | igloo |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `igloos.disk_gb`

Disk per igloo. The largest disk one igloo may have.

| | |
|---|---|
| Type | int, min 0, in GB |
| Default | `0` |
| Subcategory | Size |
| Scopes | global, policy, user_override, igloo |
| Policy merge | max |
| Control | hard |
| Restart needed | igloo |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `igloos.max_lifetime_days`

Igloo lifetime. How long an igloo may exist before it is removed. 0 means it may live for ever.

| | |
|---|---|
| Type | int, min 0, in days, 0 means no limit |
| Default | `30` |
| Subcategory | Lifetime |
| Scopes | global, policy, user_override, igloo |
| Policy merge | max |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `igloos.idle_stop_minutes`

Stop when idle after. How long an igloo may sit unused before Iglu stops it. 0 means it is never stopped for being idle.

| | |
|---|---|
| Type | int, min 0, in minutes, 0 means no limit |
| Default | `60` |
| Subcategory | Lifetime |
| Scopes | global, policy, user_override, igloo |
| Policy merge | max |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `igloos.allowed_templates`

Templates. The templates igloos may be made from, by template ID.

| | |
|---|---|
| Type | list of string |
| Default | `[]` |
| Subcategory | Templates |
| Scopes | global, policy, user_override, igloo |
| Policy merge | union |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `features.terminal`

Terminal. Whether the terminal is shown in the editor.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Workspace features |
| Scopes | global, policy, user_override, igloo |
| Policy merge | or |
| Control | advisory |
| Restart needed | igloo |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `features.extensions`

Editor extensions. Which editor extensions may be installed: none, those on the allowlist, or any from the marketplace.

| | |
|---|---|
| Type | enum (none, allowlist, marketplace) |
| Default | `"none"` |
| Subcategory | Workspace features |
| Scopes | global, policy, user_override, igloo |
| Policy merge | most_permissive |
| Control | advisory |
| Restart needed | igloo |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `features.extension_allowlist`

Extension allowlist. The extensions that may be installed in allowlist mode, by extension ID such as ms-python.python.

| | |
|---|---|
| Type | list of string |
| Default | `[]` |
| Subcategory | Workspace features |
| Scopes | global, policy, user_override, igloo |
| Policy merge | union |
| Control | advisory |
| Restart needed | igloo |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `features.sudo`

Administrator rights in the igloo. Whether the person may run commands as root (sudo) inside their igloo.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Workspace features |
| Scopes | global, policy, user_override, igloo |
| Policy merge | or |
| Control | hard |
| Restart needed | igloo |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `features.docker`

Docker. Whether containers may run inside the igloo (nesting on the hypervisor).

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Workspace features |
| Scopes | global, policy, user_override, igloo |
| Policy merge | or |
| Control | hard |
| Restart needed | igloo |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `features.snapshots`

Save points. Whether the person may take and restore save points of their igloo.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Workspace features |
| Scopes | global, policy, user_override, igloo |
| Policy merge | or |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `features.reset`

Reset. Whether the person may reset their igloo to its template.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Workspace features |
| Scopes | global, policy, user_override, igloo |
| Policy merge | or |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `sharing.share_view`

Share a view. Whether a person may let others watch their igloo.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Sharing |
| Scopes | global, policy, user_override |
| Policy merge | or |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `sharing.share_scope`

Share with. Who a view may be shared with: people in a group the person is in, or anyone who uses Iglu.

| | |
|---|---|
| Type | enum (same_group, any_user) |
| Default | `"same_group"` |
| Subcategory | Sharing |
| Scopes | global, policy, user_override |
| Policy merge | most_permissive |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `sharing.share_max_days`

Longest share. How many days a shared view may last.

| | |
|---|---|
| Type | int, min 0, in days |
| Default | `0` |
| Subcategory | Sharing |
| Scopes | global, policy, user_override |
| Policy merge | max |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `sync.settings_sync`

Settings sync. Whether editor settings follow the person from igloo to igloo.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Sync and local IDE |
| Scopes | global, policy, user_override |
| Policy merge | or |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `sync.dotfiles`

Dotfiles. Whether the person's dotfiles repository is applied to new igloos.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Sync and local IDE |
| Scopes | global, policy, user_override |
| Policy merge | or |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `sync.local_ide`

Local editor. Whether a desktop editor may connect to the igloo through Iglu's SSH gateway. It needs file upload and download on, since it would bypass them.

| | |
|---|---|
| Type | enum (off, ssh_gateway) |
| Default | `"off"` |
| Subcategory | Sync and local IDE |
| Scopes | global, policy, user_override |
| Policy merge | most_permissive |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

## Saving & archive

### `features.duplicate`

Duplicate igloos. Whether an igloo may be copied: never, by admins only, or by its owner after approval.

| | |
|---|---|
| Type | enum (off, admin_only, approval) |
| Default | `"off"` |
| Subcategory | Duplicate, transfer and export |
| Scopes | global, policy, user_override |
| Policy merge | most_permissive |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `features.transfer`

Transfer igloos. Whether an igloo may be handed to another person: never, by admins only, or by its owner after approval.

| | |
|---|---|
| Type | enum (off, admin_only, approval) |
| Default | `"off"` |
| Subcategory | Duplicate, transfer and export |
| Scopes | global, policy, user_override |
| Policy merge | most_permissive |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `features.export`

Export igloos. Whether an igloo may be exported as an archive: never, by admins only, or by its owner after approval.

| | |
|---|---|
| Type | enum (off, admin_only, approval) |
| Default | `"off"` |
| Subcategory | Duplicate, transfer and export |
| Scopes | global, policy, user_override |
| Policy merge | most_permissive |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

## Network & egress

### `network.network_mode`

Network access. What an igloo may reach outside Iglu: nothing, only the allowed egress sets and domains, or the open internet.

| | |
|---|---|
| Type | enum (none, allowlist, open) |
| Default | `"none"` |
| Subcategory | Egress |
| Scopes | global, policy, user_override, igloo |
| Policy merge | most_permissive |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `network.egress_sets`

Egress sets. The named sets of destinations an igloo may reach in allowlist mode, by egress set ID.

| | |
|---|---|
| Type | list of string |
| Default | `[]` |
| Subcategory | Egress |
| Scopes | global, policy, user_override, igloo |
| Policy merge | union |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `network.extra_domains`

Extra domains. Further domains an igloo may reach in allowlist mode.

| | |
|---|---|
| Type | list of domain |
| Default | `[]` |
| Subcategory | Egress |
| Scopes | global, policy, user_override, igloo |
| Policy merge | union |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

## Files & downloads

### `features.file_upload`

File upload. Whether files may be uploaded into an igloo from the browser.

| | |
|---|---|
| Type | enum (off, on) |
| Default | `"off"` |
| Subcategory | Transfers |
| Scopes | global, policy, user_override, igloo |
| Policy merge | most_permissive |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `features.file_download`

File download. Whether files may be downloaded from an igloo: never, after approval, or freely.

| | |
|---|---|
| Type | enum (off, approval, on) |
| Default | `"off"` |
| Subcategory | Transfers |
| Scopes | global, policy, user_override, igloo |
| Policy merge | most_permissive |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

## Security & monitoring

### `audit.command_audit`

Command audit. Whether the commands typed in an igloo's terminals are recorded. A requirement: the strictest value among a person's policies applies.

| | |
|---|---|
| Type | enum (off, commands) |
| Default | `"off"` |
| Subcategory | Command audit |
| Scopes | global, policy, user_override, igloo |
| Policy merge | strictest |
| Control | advisory |
| Restart needed | igloo |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `audit.session_recording`

Desktop session recording. Whether Windows desktop sessions are recorded. A requirement: the strictest value among a person's policies applies.

| | |
|---|---|
| Type | enum (off, on) |
| Default | `"off"` |
| Subcategory | Windows desktops |
| Scopes | global, policy, user_override, igloo |
| Policy merge | strictest |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

### `hygiene.secret_scanning`

Secret scanning. Whether commits are checked for secrets before they leave the igloo: not at all, with a warning, or blocked. A requirement: the strictest value applies.

| | |
|---|---|
| Type | enum (off, warn, block) |
| Default | `"off"` |
| Subcategory | Secret scanning |
| Scopes | global, policy, user_override, igloo |
| Policy merge | strictest |
| Control | advisory |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |

## Usage & billing

### `budget.hard_budget_stop`

Stop at the budget. Whether going over a group's budget blocks new igloo starts for its members.

| | |
|---|---|
| Type | bool |
| Default | `false` |
| Subcategory | Budgets |
| Scopes | global, policy, user_override |
| Policy merge | or |
| Control | hard |
| Restart needed | none |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

## System

### `system.auto_migrate`

Apply database migrations on startup. When on, Iglu brings its database schema up to date each time it starts. Turn it off to apply migrations yourself; Iglu then refuses to start while the schema is behind.

| | |
|---|---|
| Type | bool |
| Default | `true` |
| Subcategory | Database |
| Scopes | global |
| Control | hard |
| Restart needed | server |
| Needs a second approver | no |
| Sensitive | no |
| Since | 0.1.0 |

### `system.trusted_proxy_cidrs`

Trusted reverse proxies. Networks of the reverse proxies in front of Iglu. Only from these does Iglu believe the X-Forwarded-For header when it works out a client's address, which feeds rate limits, audit and login checks. Leave empty when clients connect directly.

| | |
|---|---|
| Type | list of cidr |
| Default | `[]` |
| Subcategory | Reverse proxy |
| Scopes | global |
| Control | hard |
| Restart needed | none |
| Needs a second approver | yes |
| Sensitive | no |
| Since | 0.1.0 |
| First-start value from | the `TRUSTED_PROXY_CIDRS` environment variable |
