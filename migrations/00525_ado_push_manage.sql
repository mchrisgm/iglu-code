-- +goose Up
-- Whether the push app consent also carries vso.code_manage, which creating
-- an Azure DevOps repository needs (spec §10.1).
ALTER TABLE ado_push_links ADD COLUMN manage boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE ado_push_links DROP COLUMN manage;
