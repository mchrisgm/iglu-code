# Settings reference

<!-- Generated from internal/registry by `make generate`. Do not edit. -->

Every setting in Iglu's registry, by category in the order of Admin → Settings.
Values set in the environment before Iglu can read its database (bootstrap values)
are listed in the README instead.

## Identity & sessions

### `identity.session_lifetime`

Session lifetime. How long after signing in a session ends, however active it is. The person then signs in again.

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
