-- +goose Up
-- One igloo's lines in the live console's drawer (spec §19.5): most lines
-- are about none, so only those that name one are indexed.
CREATE INDEX platform_logs_igloo ON platform_logs ((line->>'igloo_id'), ts DESC) WHERE line->>'igloo_id' IS NOT NULL;

-- +goose Down
DROP INDEX platform_logs_igloo;
