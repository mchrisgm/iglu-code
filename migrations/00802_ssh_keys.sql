-- +goose Up
-- SSH public keys people registered on Profile, for the SSH gateway (spec
-- §26.3, §27). One key belongs to one person, so it names them.
CREATE TABLE ssh_keys (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    label text NOT NULL CHECK (label <> ''),
    -- One line of an authorized_keys file, without a comment.
    public_key text NOT NULL,
    -- As ssh-keygen -l shows it: SHA256:…
    fingerprint text NOT NULL UNIQUE,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    last_used_at timestamptz
);
CREATE INDEX ssh_keys_user_id ON ssh_keys (user_id);

-- +goose Down
DROP TABLE ssh_keys;
