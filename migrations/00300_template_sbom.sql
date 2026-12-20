-- +goose Up
-- The SBOM of a template version (spec §12.7), as imported by
-- `iglu-admin template register`; sbom_ref holds its sha256.
ALTER TABLE templates ADD COLUMN sbom_json jsonb;

-- +goose Down
ALTER TABLE templates DROP COLUMN sbom_json;
