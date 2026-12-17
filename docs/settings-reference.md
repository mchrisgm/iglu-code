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
