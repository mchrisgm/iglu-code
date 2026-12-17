# Settings reference

<!-- Generated from internal/registry by `make generate`. Do not edit. -->

Every setting in Iglu's registry, by category in the order of Admin → Settings.
Values set in the environment before Iglu can read its database (bootstrap values)
are listed in the README instead.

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
