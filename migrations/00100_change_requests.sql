-- +goose Up
-- Change requests (spec §13.1): a change to the control plane waits here for a
-- second person. The row keeps the request as its author sent it; approving
-- runs it again, in the transaction that marks the row applied (D-202).
CREATE TABLE change_requests (
    id               uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    author_id        uuid        REFERENCES users (id) ON DELETE SET NULL,
    -- The sign-in provider of the author's session: roles count only in some.
    author_provider  text        NOT NULL,
    -- What kind of object changes, such as policy, and which one. target_id is
    -- empty for an object that does not exist yet, until the request applies.
    kind             text        NOT NULL CHECK (length(kind) BETWEEN 1 AND 50),
    target_id        text        NOT NULL DEFAULT '',
    -- The request to run: the API operation, its method, path and JSON body.
    operation        text        NOT NULL,
    method           text        NOT NULL CHECK (method IN ('POST', 'PUT', 'PATCH', 'DELETE')),
    path             text        NOT NULL,
    body             jsonb,
    -- The object before the change and with it, as the API shows it.
    before_json      jsonb,
    after_json       jsonb,
    reason           text        NOT NULL DEFAULT '' CHECK (length(reason) <= 1000),
    impact_json      jsonb,
    status           text        NOT NULL CHECK (status IN ('pending', 'approved', 'rejected', 'applied', 'expired', 'withdrawn')),
    -- How it came to apply: second-approved, or at once because approval was
    -- off, Iglu was in bootstrap mode, or it was an emergency.
    mode             text        NOT NULL DEFAULT 'four_eyes' CHECK (mode IN ('four_eyes', 'off', 'bootstrap', 'emergency')),
    -- Not empty once the request can no longer apply as written ("stale,
    -- rebase needed"): its author withdraws it and proposes the change again.
    stale_reason     text        NOT NULL DEFAULT '' CHECK (length(stale_reason) <= 1000),
    created_at       timestamptz NOT NULL DEFAULT now(),
    expires_at       timestamptz NOT NULL,
    decided_by       uuid        REFERENCES users (id) ON DELETE SET NULL,
    decided_at       timestamptz,
    decision_comment text        NOT NULL DEFAULT '' CHECK (length(decision_comment) <= 1000),
    applied_at       timestamptz
);
CREATE INDEX change_requests_queue ON change_requests (status, created_at DESC);
CREATE INDEX change_requests_author ON change_requests (author_id, created_at DESC);
CREATE INDEX change_requests_target ON change_requests (kind, target_id) WHERE status = 'pending';

-- One row once bootstrap mode has ended, which it does for good (§13.1).
CREATE TABLE change_approval_state (
    one                boolean     PRIMARY KEY DEFAULT true CHECK (one),
    bootstrap_ended_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE change_approval_state;
DROP TABLE change_requests;
