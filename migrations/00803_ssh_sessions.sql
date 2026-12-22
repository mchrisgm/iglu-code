-- +goose Up
-- A connection through the SSH gateway (spec §26.3) is a row of tunnels too:
-- it is checked, killed, metered and kept in the same way. Port and site stay
-- null, and ssh_key_id is the key it came with.
ALTER TABLE tunnels
    ADD COLUMN kind text NOT NULL DEFAULT 'tunnel' CHECK (kind IN ('tunnel', 'ssh')),
    ADD COLUMN ssh_key_id uuid REFERENCES ssh_keys (id) ON DELETE SET NULL;

-- +goose Down
ALTER TABLE tunnels DROP COLUMN ssh_key_id, DROP COLUMN kind;
