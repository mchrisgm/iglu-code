-- +goose Up
-- How much of a limit a client or person has used in the last minute,
-- counted by all Iglu servers together (spec §15.3): a sign-in start, a
-- download, an approval, an AI assistant's call. Unlogged: after a crash or
-- a failover everyone starts with a full allowance.
CREATE UNLOGGED TABLE rate_limits (
    key     text             PRIMARY KEY, -- what is limited, and whose
    tokens  double precision NOT NULL,    -- left at that moment; it refills evenly
    allowed boolean          NOT NULL,    -- whether the last request was let through
    at      timestamptz      NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE rate_limits;
