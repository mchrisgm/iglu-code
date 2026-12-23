-- +goose Up
-- Full exports of igloos (spec §25.3): a vzdump backup on the export storage,
-- which outlives its igloo. made_of is what an import starts from.
CREATE TABLE igloo_exports (
    id          uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    igloo_id    uuid        REFERENCES igloos (id) ON DELETE SET NULL,
    igloo_name  text        NOT NULL,
    owner_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    -- Null once the admin's data is erased: the file is still there.
    exported_by uuid        REFERENCES users (id) ON DELETE SET NULL,
    reason      text        NOT NULL CHECK (length(reason) BETWEEN 1 AND 2000),
    made_of     jsonb       NOT NULL,
    status      text        NOT NULL DEFAULT 'making' CHECK (status IN ('making', 'ready', 'failed')),
    storage     text        NOT NULL,
    node        text        NOT NULL,
    -- The volume id on the storage, once it is made.
    file        text        NOT NULL DEFAULT '',
    bytes       bigint      NOT NULL DEFAULT 0,
    problem     text        NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now(),
    ended_at    timestamptz
);
CREATE INDEX igloo_exports_igloo ON igloo_exports (igloo_id);
CREATE INDEX igloo_exports_owner ON igloo_exports (owner_id);
CREATE INDEX igloo_exports_by ON igloo_exports (exported_by);

-- The node that has the file an igloo is imported from (restore_from); null
-- for any other igloo.
ALTER TABLE igloos ADD COLUMN import_node text;

-- +goose Down
ALTER TABLE igloos DROP COLUMN import_node;
DROP TABLE igloo_exports;
