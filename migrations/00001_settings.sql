-- +goose Up
-- Setting values only; definitions live in the code registry (spec §5.7, §27).
-- updated_by and change_request_id become foreign keys in the migrations that
-- create users and change_requests.
CREATE TABLE settings (
    key               text        PRIMARY KEY,
    value_json        jsonb       NOT NULL,
    updated_by        uuid,
    updated_at        timestamptz NOT NULL DEFAULT now(),
    change_request_id uuid
);

-- +goose Down
DROP TABLE settings;
