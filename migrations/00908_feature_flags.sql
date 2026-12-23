-- +goose Up
-- Feature flags (spec §15.4): on which release channel a feature is on, where an
-- admin chose it. Without a row the release decides (internal/entitlements).
CREATE TABLE feature_flags (
    key                 text        PRIMARY KEY, -- the policy field of the feature
    channel_states_json jsonb       NOT NULL,    -- {"stable": bool, "preview": bool}
    updated_by          uuid        REFERENCES users (id) ON DELETE SET NULL,
    updated_at          timestamptz NOT NULL DEFAULT now()
);
CREATE TRIGGER entitlements_feature_flags AFTER INSERT OR UPDATE OR DELETE ON feature_flags
    FOR EACH STATEMENT EXECUTE FUNCTION notify_entitlements();

-- +goose Down
DROP TABLE feature_flags;
