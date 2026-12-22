-- +goose Up
-- Data owners review the grants for their sources in access reviews
-- (spec §8.1, §8.7, §13.3). subject_id is the data access grant.
ALTER TABLE access_review_items DROP CONSTRAINT access_review_items_subject_type_check;
ALTER TABLE access_review_items ADD CONSTRAINT access_review_items_subject_type_check
    CHECK (subject_type IN ('membership', 'external_member', 'override', 'grant', 'role_assignment', 'barrier_crossing', 'pending_member', 'data_grant'));

-- +goose Down
DELETE FROM access_review_items WHERE subject_type = 'data_grant';
ALTER TABLE access_review_items DROP CONSTRAINT access_review_items_subject_type_check;
ALTER TABLE access_review_items ADD CONSTRAINT access_review_items_subject_type_check
    CHECK (subject_type IN ('membership', 'external_member', 'override', 'grant', 'role_assignment', 'barrier_crossing', 'pending_member'));
