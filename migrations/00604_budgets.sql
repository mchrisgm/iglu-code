-- +goose Up
-- A group's monthly budget (spec §14.4), for what is billed to it and to the
-- groups below it; amounts are in the currency of the month's rates. No
-- amount means no budget: the row stays for its version.
CREATE TABLE group_budgets (
    group_id          uuid             PRIMARY KEY REFERENCES groups (id) ON DELETE CASCADE,
    amount            double precision CHECK (amount > 0),
    -- Percentages, in order.
    alert_thresholds  integer[]        NOT NULL DEFAULT '{50,80,100}',
    version           integer          NOT NULL DEFAULT 1,
    updated_by        uuid             REFERENCES users (id) ON DELETE SET NULL,
    updated_at        timestamptz      NOT NULL DEFAULT now(),
    change_request_id uuid             REFERENCES change_requests (id) ON DELETE SET NULL
);

-- What is billed to each group itself this month, brought up to date every
-- few minutes, so that a start can be checked against a budget.
CREATE TABLE group_spend (
    group_id   uuid             PRIMARY KEY REFERENCES groups (id) ON DELETE CASCADE,
    month      text             NOT NULL,
    spent      double precision NOT NULL,
    updated_at timestamptz      NOT NULL DEFAULT now()
);

-- More money for one month, asked for by a group owner.
CREATE TABLE budget_topups (
    id           uuid             PRIMARY KEY DEFAULT uuidv7(),
    group_id     uuid             NOT NULL REFERENCES groups (id) ON DELETE CASCADE,
    month        text             NOT NULL,
    amount       double precision NOT NULL CHECK (amount > 0),
    reason       text             NOT NULL,
    status       text             NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'rejected')),
    requested_by uuid             REFERENCES users (id) ON DELETE SET NULL,
    requested_at timestamptz      NOT NULL DEFAULT now(),
    decided_by   uuid             REFERENCES users (id) ON DELETE SET NULL,
    decided_at   timestamptz,
    note         text             NOT NULL DEFAULT ''
);
CREATE INDEX budget_topups_group ON budget_topups (group_id, month);
CREATE UNIQUE INDEX budget_topups_pending ON budget_topups (group_id, month) WHERE status = 'pending';

-- The alert thresholds a month has crossed; one no longer crossed, after a
-- raise or a top-up, is taken away and may be crossed again.
CREATE TABLE budget_events (
    group_id  uuid             NOT NULL REFERENCES groups (id) ON DELETE CASCADE,
    month     text             NOT NULL,
    threshold integer          NOT NULL,
    spent     double precision NOT NULL,
    budget    double precision NOT NULL,
    at        timestamptz      NOT NULL DEFAULT now(),
    PRIMARY KEY (group_id, month, threshold)
);

-- A budget changed or topped up reaches running igloos and always-on sites at
-- once (spec §12.5).
CREATE TRIGGER entitlements_group_budgets AFTER INSERT OR UPDATE OR DELETE ON group_budgets
    FOR EACH STATEMENT EXECUTE FUNCTION notify_entitlements();
CREATE TRIGGER entitlements_budget_topups AFTER UPDATE ON budget_topups
    FOR EACH STATEMENT EXECUTE FUNCTION notify_entitlements();

-- +goose Down
DROP TABLE budget_events;
DROP TABLE budget_topups;
DROP TABLE group_spend;
DROP TABLE group_budgets;
