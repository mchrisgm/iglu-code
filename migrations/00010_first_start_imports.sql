-- +goose Up
-- Environment values that are imported once, at the first start that has
-- them, and never again (spec §4.1: ROLE_MAP is bootstrap only). A row here
-- means the import has been done.
CREATE TABLE first_start_imports (
    name        text        PRIMARY KEY,
    imported_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE first_start_imports;
