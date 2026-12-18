-- +goose Up
-- Answers to igloo actions sent with an Idempotency-Key (spec §12.1): for 24
-- hours the same key from the same person gets the first answer back
-- instead of acting again.
CREATE TABLE idempotency_keys (
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    key        text        NOT NULL CHECK (key ~ '^[!-~]{1,255}$'),
    -- What the key was first used for; another use of it is refused.
    operation  text        NOT NULL,
    target     text        NOT NULL,
    -- 0 while the first request is still running.
    status     integer     NOT NULL DEFAULT 0,
    body       bytea,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, key)
);

-- +goose Down
DROP TABLE idempotency_keys;
