-- +goose Up
-- Active wall crossings are access review items, reviewed by compliance
-- (spec §5.9, §13.3). subject_id is the crossing's id.
ALTER TABLE access_review_items DROP CONSTRAINT access_review_items_subject_type_check;
ALTER TABLE access_review_items ADD CONSTRAINT access_review_items_subject_type_check
    CHECK (subject_type IN ('membership', 'external_member', 'override', 'grant', 'role_assignment', 'barrier_crossing'));

-- +goose Down
DELETE FROM access_review_items WHERE subject_type = 'barrier_crossing';
ALTER TABLE access_review_items DROP CONSTRAINT access_review_items_subject_type_check;
ALTER TABLE access_review_items ADD CONSTRAINT access_review_items_subject_type_check
    CHECK (subject_type IN ('membership', 'external_member', 'override', 'grant', 'role_assignment'));
