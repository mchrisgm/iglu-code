-- +goose Up
-- Access reviews (spec §13.3): a campaign asks reviewers to keep or remove
-- each access in its scope by a due date. A recurring campaign makes the
-- next one when it starts (D-211).
CREATE TABLE access_review_campaigns (
    id            uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    name          text        NOT NULL CHECK (length(btrim(name)) BETWEEN 1 AND 200),
    -- NULL reviews everything; otherwise the direct members of these groups.
    -- Not foreign keys: a group deleted later has nothing left to review.
    scope_group_ids uuid[],
    reviewer_rule text        NOT NULL CHECK (reviewer_rule IN ('group_owners', 'managers', 'named_users')),
    -- The reviewers of a named_users campaign. A person deleted later is skipped.
    reviewer_ids  uuid[]      NOT NULL DEFAULT '{}',
    cadence       text        NOT NULL CHECK (cadence IN ('one_off', 'quarterly', 'semiannual', 'annual')),
    start_at      timestamptz NOT NULL,
    due_at        timestamptz NOT NULL,
    auto_action_on_no_response text NOT NULL CHECK (auto_action_on_no_response IN ('keep', 'remove')),
    status        text        NOT NULL DEFAULT 'scheduled' CHECK (status IN ('scheduled', 'open', 'closed')),
    -- The campaign this one repeats; one repeat each.
    previous_id   uuid        UNIQUE REFERENCES access_review_campaigns (id) ON DELETE SET NULL,
    created_by    uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    started_at    timestamptz,
    closed_at     timestamptz,
    CONSTRAINT access_review_campaigns_dates CHECK (due_at > start_at),
    CONSTRAINT access_review_campaigns_named CHECK (reviewer_rule <> 'named_users' OR cardinality(reviewer_ids) > 0)
);
CREATE INDEX access_review_campaigns_status ON access_review_campaigns (status, start_at);

-- One access to keep or remove. subject_id names it: the group of a
-- membership, the person of an override, the grant or the role assignment.
CREATE TABLE access_review_items (
    id            uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    campaign_id   uuid        NOT NULL REFERENCES access_review_campaigns (id) ON DELETE CASCADE,
    subject_type  text        NOT NULL CHECK (subject_type IN ('membership', 'external_member', 'override', 'grant', 'role_assignment')),
    subject_id    text        NOT NULL CHECK (length(subject_id) BETWEEN 1 AND 200),
    -- The group the item is listed under, for memberships.
    group_id      uuid        REFERENCES groups (id) ON DELETE SET NULL,
    -- Whose access it is; NULL for a role given to a group.
    user_id       uuid        REFERENCES users (id) ON DELETE CASCADE,
    -- Who decides. NULL leaves it to everyone holding reviewer_pool.
    reviewer_id   uuid        REFERENCES users (id) ON DELETE SET NULL,
    reviewer_pool text        NOT NULL DEFAULT '' CHECK (length(reviewer_pool) <= 100),
    decision      text        CHECK (decision IN ('keep', 'remove')),
    reason        text        NOT NULL DEFAULT '' CHECK (length(reason) <= 1000),
    decided_by    uuid        REFERENCES users (id) ON DELETE SET NULL,
    decided_at    timestamptz,
    -- When a removal took effect, or why it could not.
    applied_at    timestamptz,
    apply_error   text        NOT NULL DEFAULT '' CHECK (length(apply_error) <= 1000),
    CONSTRAINT access_review_items_informational CHECK (subject_type <> 'external_member' OR decision IS NULL),
    CONSTRAINT access_review_items_reason CHECK (decision IS DISTINCT FROM 'remove' OR length(btrim(reason)) > 0 OR decided_by IS NULL)
);
CREATE UNIQUE INDEX access_review_items_subject ON access_review_items (campaign_id, subject_type, subject_id, coalesce(user_id::text, ''));
CREATE INDEX access_review_items_reviewer ON access_review_items (reviewer_id) WHERE decision IS NULL;
CREATE INDEX access_review_items_user ON access_review_items (user_id);

-- +goose Down
DROP TABLE access_review_items;
DROP TABLE access_review_campaigns;
