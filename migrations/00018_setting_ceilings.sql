-- +goose Up
-- Global ceilings (spec §5.3 step 5, §5.7): a cap on what any policy gives,
-- kept apart from the global value, which is only what people get when no
-- policy sets the field (D-092).
CREATE TABLE setting_ceilings (
    key               text        PRIMARY KEY,
    value_json        jsonb       NOT NULL,
    updated_by        uuid        REFERENCES users (id) ON DELETE SET NULL,
    updated_at        timestamptz NOT NULL DEFAULT now(),
    change_request_id uuid
);

-- +goose Down
DROP TABLE setting_ceilings;
