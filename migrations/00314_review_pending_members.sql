-- +goose Up
-- Access reviews list people invited into a group who never signed in
-- (spec §4.2, §13.3). subject_id is "<pending user id>:<group id>".
ALTER TABLE access_review_items DROP CONSTRAINT access_review_items_subject_type_check;
ALTER TABLE access_review_items ADD CONSTRAINT access_review_items_subject_type_check
    CHECK (subject_type IN ('membership', 'external_member', 'override', 'grant', 'role_assignment', 'barrier_crossing', 'pending_member'));

-- +goose Down
DELETE FROM access_review_items WHERE subject_type = 'pending_member';
ALTER TABLE access_review_items DROP CONSTRAINT access_review_items_subject_type_check;
ALTER TABLE access_review_items ADD CONSTRAINT access_review_items_subject_type_check
    CHECK (subject_type IN ('membership', 'external_member', 'override', 'grant', 'role_assignment', 'barrier_crossing'));
