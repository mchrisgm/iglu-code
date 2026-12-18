-- +goose Up
-- User overrides (spec §5.1): fields set for one person, after every policy,
-- with a reason and an optional end. One per person; a change replaces it.
-- Values are checked against the settings registry in code.
CREATE TABLE user_overrides (
    user_id    uuid        PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    -- Field key → value, only the fields the override sets.
    fields     jsonb       NOT NULL CHECK (jsonb_typeof(fields) = 'object' AND fields <> '{}'),
    reason     text        NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    -- No end means until someone removes it.
    expires_at timestamptz,
    version    integer     NOT NULL DEFAULT 1,
    updated_by uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TRIGGER entitlements_user_overrides AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON user_overrides
    FOR EACH STATEMENT EXECUTE FUNCTION notify_entitlements();

-- +goose Down
DROP TRIGGER entitlements_user_overrides ON user_overrides;
DROP TABLE user_overrides;
