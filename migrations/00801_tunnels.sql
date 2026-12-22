-- +goose Up
-- Connections the iglu command opened from its person's own computer into an
-- igloo (spec §24.7, §27): one row for each port or site of each command that
-- runs, open until closed_at is set.
CREATE TABLE tunnels (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    -- No foreign key, like the other usage tables: the record outlives the igloo.
    igloo_id uuid NOT NULL,
    token_id uuid REFERENCES cli_tokens (id) ON DELETE SET NULL,
    -- Set for a hosted site opened by its name.
    site_id uuid REFERENCES sites (id) ON DELETE SET NULL,
    -- The app's port; null for a site that is a folder or a snapshot.
    port integer CHECK (port BETWEEN 1 AND 65535),
    opened_at timestamptz NOT NULL,
    -- Moved every few seconds by the server that holds the tunnel. One that
    -- stands still belonged to a server that stopped without closing it.
    seen_at timestamptz NOT NULL,
    closed_at timestamptz,
    close_reason text NOT NULL DEFAULT '',
    -- In is towards the igloo, out is towards the person's computer.
    bytes_in bigint NOT NULL DEFAULT 0,
    bytes_out bigint NOT NULL DEFAULT 0,
    -- An admin asked for it to be cut; the server that holds it does so.
    killed_at timestamptz
);
CREATE INDEX tunnels_open ON tunnels (igloo_id) WHERE closed_at IS NULL;
CREATE INDEX tunnels_user_id ON tunnels (user_id);
CREATE INDEX tunnels_opened_at ON tunnels (opened_at);

-- +goose Down
DROP TABLE tunnels;
