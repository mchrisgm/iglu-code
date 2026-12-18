-- +goose Up
-- Igloo templates (spec §12.7): one row per built version. id names the
-- template (igloos.template_id and the igloos.allowed_templates policy use
-- it); several versions of one template can exist.
CREATE TABLE templates (
    id                    text        NOT NULL CHECK (id ~ '^[a-z0-9][a-z0-9-]{0,62}$'),
    version               text        NOT NULL CHECK (version ~ '^[0-9A-Za-z][0-9A-Za-z.+-]{0,62}$'),
    name                  text        NOT NULL,
    description           text        NOT NULL DEFAULT '',
    flavour               text        NOT NULL,
    build_id              text        NOT NULL DEFAULT '',
    status                text        NOT NULL DEFAULT 'current' CHECK (status IN ('current', 'deprecated', 'blocked')),
    vmid                  integer     NOT NULL CHECK (vmid BETWEEN 100 AND 999999999),
    built_at              timestamptz NOT NULL DEFAULT now(),
    agent_version         text        NOT NULL DEFAULT '',
    package_manifest_json jsonb       NOT NULL DEFAULT '{}',
    sbom_ref              text        NOT NULL DEFAULT '',
    vuln_summary_json     jsonb       NOT NULL DEFAULT '{}',
    scanned_at            timestamptz,
    min_role              text        NOT NULL DEFAULT '',
    enrol_key_hash        bytea,
    PRIMARY KEY (id, version)
);

-- +goose Down
DROP TABLE templates;
