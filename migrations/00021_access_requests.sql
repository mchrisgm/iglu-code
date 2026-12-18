-- +goose Up
-- Access requests and the temporary grants they create (spec §5.5). A
-- request asks for one policy field's value for some days; an approval
-- writes a grant that ends by itself. Values and the longest duration are
-- checked against the settings registry in code.
CREATE TABLE access_requests (
    id            uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id       uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    field         text        NOT NULL,
    value         jsonb       NOT NULL,
    justification text        NOT NULL CHECK (length(btrim(justification)) BETWEEN 1 AND 1000),
    days          integer     NOT NULL CHECK (days BETWEEN 1 AND 365),
    status        text        NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'denied', 'withdrawn')),
    decided_by    uuid        REFERENCES users (id) ON DELETE SET NULL,
    decided_at    timestamptz,
    note          text        NOT NULL DEFAULT '' CHECK (length(note) <= 500),
    created_at    timestamptz NOT NULL DEFAULT now(),
    -- A decision has a time; a pending request has none.
    CHECK ((status = 'pending') = (decided_at IS NULL))
);
-- One open request per person and field.
CREATE UNIQUE INDEX access_requests_open ON access_requests (user_id, field) WHERE status = 'pending';
CREATE INDEX access_requests_pending ON access_requests (created_at) WHERE status = 'pending';

CREATE TABLE grants (
    id         uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    request_id uuid        NOT NULL UNIQUE REFERENCES access_requests (id) ON DELETE CASCADE,
    field      text        NOT NULL,
    value      jsonb       NOT NULL,
    granted_by uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL CHECK (expires_at > created_at)
);
CREATE INDEX grants_user ON grants (user_id, expires_at);

CREATE TRIGGER entitlements_grants AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON grants
    FOR EACH STATEMENT EXECUTE FUNCTION notify_entitlements();

-- +goose Down
DROP TRIGGER entitlements_grants ON grants;
DROP TABLE grants;
DROP TABLE access_requests;
