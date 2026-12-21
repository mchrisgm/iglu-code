-- +goose Up
-- Practice igloos (spec §29.3): short-lived igloos for tutorials. They run
-- in their own pool, count against no personal or team quota and are
-- deleted 24 hours after they are made. tutorial_id is the tutorial that
-- asked for one, for the label and the audit trail.
ALTER TABLE igloos
    ADD COLUMN practice boolean NOT NULL DEFAULT false,
    ADD COLUMN practice_tutorial text CHECK (practice_tutorial ~ '^[a-z0-9][a-z0-9-]{0,59}$'),
    ADD CONSTRAINT igloos_practice_tutorial CHECK (practice = (practice_tutorial IS NOT NULL));

CREATE INDEX igloos_practice ON igloos (created_at) WHERE practice;

-- +goose Down
DROP INDEX igloos_practice;
ALTER TABLE igloos DROP CONSTRAINT igloos_practice_tutorial, DROP COLUMN practice_tutorial, DROP COLUMN practice;
