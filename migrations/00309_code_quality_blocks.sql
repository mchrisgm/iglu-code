-- +goose Up
-- Commits the firm's code-quality checks stopped in enforce mode, per igloo
-- and day (spec §12.21): counts only, never code or file names. The agent
-- reports each day's count from the igloo's spool; owner_id lets the weekly
-- report group them by the owner's groups. No foreign key to igloos, so a
-- deleted igloo's counts stay in the report.
CREATE TABLE code_quality_blocks (
    igloo_id uuid    NOT NULL,
    owner_id uuid    NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    day      date    NOT NULL,
    blocks   integer NOT NULL CHECK (blocks >= 0),
    PRIMARY KEY (igloo_id, day)
);
CREATE INDEX code_quality_blocks_day ON code_quality_blocks (day);

-- +goose Down
DROP TABLE code_quality_blocks;
