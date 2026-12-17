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
| `updated_by` | `uuid` | yes | The user who last changed it. Becomes a foreign key to `users` when that table exists. |
| `updated_at` | `timestamptz` | no | Defaults to `now()`. |
| `change_request_id` | `uuid` | yes | The change request that applied it. Becomes a foreign key to `change_requests`. |

Indexes: the primary key on `key`.

## Internal

### `goose_db_version`

Created and maintained by goose to record which migrations have been applied. Iglu
never writes to it directly.
