-- +goose Up
-- The token Iglu presents to an igloo's agent (spec §12.4). The agent keeps
-- only its hash, so Iglu keeps it sealed with IGLU_ENC_KEYS, the reverse of
-- agent_token_hash.
ALTER TABLE igloos ADD COLUMN agent_control_sealed bytea;

-- +goose Down
ALTER TABLE igloos DROP COLUMN agent_control_sealed;
