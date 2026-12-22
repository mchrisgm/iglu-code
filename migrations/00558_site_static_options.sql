-- +goose Up
-- A static site's index file and single-page-app fallback (spec §24.2).
ALTER TABLE sites
    ADD COLUMN index_file   text    NOT NULL DEFAULT 'index.html',
    ADD COLUMN spa_fallback boolean NOT NULL DEFAULT true;

-- +goose Down
ALTER TABLE sites DROP COLUMN index_file, DROP COLUMN spa_fallback;
