-- +goose Up
-- The audit log (spec §21): append-only, one hash chain for every instance.
-- hash = SHA-256(prev_hash || canonical JSON of the stored row), computed in
-- internal/audit, so a changed, removed or reordered row breaks the chain.
-- Personal fields are sealed with the person's own data key (§21.1); deleting
-- that key leaves the row and the chain intact but unreadable.
CREATE TABLE audit_events (
    id                bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    ts                timestamptz NOT NULL,
    -- No foreign key: rows outlive the people they name.
    actor_user_id     uuid,
    actor_display_enc bytea,
    actor_upn_hmac    bytea,
    actor_roles       text[]      NOT NULL DEFAULT '{}',
    auth_provider     text        NOT NULL DEFAULT '' CHECK (auth_provider IN ('', 'microsoft', 'github')),
    session_id        text        NOT NULL DEFAULT '',
    action            text        NOT NULL CHECK (action ~ '^[a-z][a-z_]*(\.[a-z][a-z_]*)+$'),
    target_type       text        NOT NULL DEFAULT '',
    target_id         text        NOT NULL DEFAULT '',
    outcome           text        NOT NULL CHECK (outcome IN ('success', 'failure', 'denied')),
    ip_enc            bytea,
    user_agent_enc    bytea,
    request_id        text        NOT NULL DEFAULT '',
    details_json      jsonb       NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(details_json) = 'object'),
    prev_hash         bytea       NOT NULL CHECK (length(prev_hash) = 32),
    hash              bytea       NOT NULL UNIQUE CHECK (length(hash) = 32)
);
CREATE INDEX audit_events_ts ON audit_events (ts);
CREATE INDEX audit_events_actor ON audit_events (actor_user_id, ts);
CREATE INDEX audit_events_action ON audit_events (action text_pattern_ops, ts);
CREATE INDEX audit_events_target ON audit_events (target_type, target_id, ts);

-- A row is never changed. Deleting old rows is retention's job (§21), and the
-- app's database user has no DELETE on this table (docs/ops/audit-grants.sql).
-- +goose StatementBegin
CREATE FUNCTION audit_events_unchangeable() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'audit_events rows cannot be changed';
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER audit_events_no_update BEFORE UPDATE ON audit_events
    FOR EACH ROW EXECUTE FUNCTION audit_events_unchangeable();
CREATE TRIGGER audit_events_no_truncate BEFORE TRUNCATE ON audit_events
    FOR EACH STATEMENT EXECUTE FUNCTION audit_events_unchangeable();

-- Each person's data key (§21.1), sealed by the keyring. Deleting the row
-- crypto-shreds everything sealed with it, and deleting the person does too.
CREATE TABLE user_data_keys (
    user_id    uuid        PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    key_enc    bytea       NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- Server-wide keys made on first use, sealed by the keyring; for now only the
-- key of the UPN lookup index (§21.1).
CREATE TABLE server_keys (
    name       text        PRIMARY KEY,
    key_enc    bytea       NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE server_keys;
DROP TABLE user_data_keys;
DROP TABLE audit_events;
DROP FUNCTION audit_events_unchangeable();
