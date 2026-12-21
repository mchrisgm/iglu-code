-- +goose Up
-- People who linked Iglu's Azure DevOps push app (spec §10, D-169 5c): the
-- push app's refresh token, sealed, and the Microsoft account (oid) that
-- consented, which must be the person's own.
CREATE TABLE ado_push_links (
    user_id       uuid        PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    subject       text        NOT NULL,
    refresh_token bytea       NOT NULL,
    linked_at     timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE ado_push_links;
