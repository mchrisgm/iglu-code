-- +goose Up
-- Download requests (spec §16.2): the files a person asked to take out of an
-- igloo, what the checks found, who may decide, and the link once approved.
-- The rows are metadata only and outlive the igloo, beside the audit log; the
-- file contents live in the staging store until downloaded, expired or
-- rejected for 7 days (D-501).
CREATE TABLE download_requests (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    igloo_id         uuid NOT NULL,
    igloo_name       text NOT NULL,
    -- Erasing the person deletes their requests (spec §21.1, D-507).
    requester_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    justification    text NOT NULL DEFAULT '' CHECK (length(justification) <= 2000),
    status           text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'rejected', 'expired')),
    -- [{path, size, sha256, mime}], in the order chosen.
    files            jsonb NOT NULL,
    total_bytes      bigint NOT NULL CHECK (total_bytes >= 0),
    -- What the checks found: {blocked: [...], findings: [...]}.
    checks           jsonb NOT NULL DEFAULT '{}',
    -- The igloo's download_approval object when it was asked.
    rules            jsonb NOT NULL,
    -- The groups whose policies set file_download to approval.
    group_ids        uuid[] NOT NULL DEFAULT '{}',
    approvals_needed int NOT NULL DEFAULT 1 CHECK (approvals_needed BETWEEN 1 AND 2),
    auto_approved    boolean NOT NULL DEFAULT false,
    created_at       timestamptz NOT NULL DEFAULT now(),
    expires_at       timestamptz NOT NULL,
    decided_at       timestamptz,
    link_expires_at  timestamptz,
    uses_left        int CHECK (uses_left >= 0),
    -- Whether the files are still in the staging store.
    staged           boolean NOT NULL DEFAULT true
);
CREATE INDEX download_requests_requester ON download_requests (requester_id, created_at DESC);
CREATE INDEX download_requests_staged ON download_requests (status) WHERE staged;

-- Who may decide a request, resolved when it was asked.
CREATE TABLE download_approvers (
    request_id uuid NOT NULL REFERENCES download_requests (id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    PRIMARY KEY (request_id, user_id)
);
CREATE INDEX download_approvers_user ON download_approvers (user_id);

-- Each approver's decision; two distinct ones when min_approvals is 2.
CREATE TABLE download_decisions (
    request_id  uuid NOT NULL REFERENCES download_requests (id) ON DELETE CASCADE,
    -- An erased approver's decision goes; the audit log keeps it pseudonymised.
    approver_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    approve     boolean NOT NULL,
    comment     text NOT NULL DEFAULT '' CHECK (length(comment) <= 2000),
    decided_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (request_id, approver_id)
);

-- +goose Down
DROP TABLE download_decisions;
DROP TABLE download_approvers;
DROP TABLE download_requests;
