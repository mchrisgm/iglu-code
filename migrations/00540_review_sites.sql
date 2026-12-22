-- +goose Up
-- Access reviews include hosted sites shared firm-wide for more than 30 days
-- (spec §13.3). subject_id is the site.
ALTER TABLE access_review_items DROP CONSTRAINT access_review_items_subject_type_check;
ALTER TABLE access_review_items ADD CONSTRAINT access_review_items_subject_type_check
    CHECK (subject_type IN ('membership', 'external_member', 'override', 'grant', 'role_assignment', 'barrier_crossing', 'pending_member', 'data_grant', 'site'));

-- +goose Down
DELETE FROM access_review_items WHERE subject_type = 'site';
ALTER TABLE access_review_items DROP CONSTRAINT access_review_items_subject_type_check;
ALTER TABLE access_review_items ADD CONSTRAINT access_review_items_subject_type_check
    CHECK (subject_type IN ('membership', 'external_member', 'override', 'grant', 'role_assignment', 'barrier_crossing', 'pending_member', 'data_grant'));
