-- +goose Up
-- Team templates (spec §12.16): template versions that a person made from an
-- igloo of theirs, for the groups they shared it with. They are rows of
-- templates, so that an igloo is built from one as from an official template.
-- Their ids start with team-, which official ones may not (D-711).
ALTER TABLE templates
    ADD COLUMN scope text NOT NULL DEFAULT 'official' CHECK (scope IN ('official', 'team')),
    -- The group it belongs to and that pays for its disk; it outlives its author.
    ADD COLUMN owner_group_id uuid REFERENCES groups (id) ON DELETE SET NULL,
    ADD COLUMN author_id uuid REFERENCES users (id) ON DELETE SET NULL,
    -- The groups its author was in when it was published. A barrier between one
    -- of them and a person hides it from them, wherever the author went since.
    ADD COLUMN author_groups uuid[] NOT NULL DEFAULT '{}',
    -- The official template version it came from.
    ADD COLUMN based_on_template_id text NOT NULL DEFAULT '',
    ADD COLUMN based_on_version text NOT NULL DEFAULT '',
    ADD COLUMN version_note text NOT NULL DEFAULT '',
    -- Why Iglu changed its status, such as that the version below was blocked.
    ADD COLUMN status_note text NOT NULL DEFAULT '',
    -- The size of its disk, which no igloo made from it can go below.
    ADD COLUMN disk_gb integer NOT NULL DEFAULT 0,
    -- Deleted: its container goes, the row stays for the igloos made from it.
    ADD COLUMN deleted_at timestamptz,
    ADD COLUMN container_gone_at timestamptz,
    -- When Iglu last tried its nightly scan.
    ADD COLUMN rescanned_at timestamptz,
    ADD CONSTRAINT templates_team CHECK (scope = 'official' OR id LIKE 'team-%' AND based_on_template_id <> '');
CREATE INDEX templates_owner_group ON templates (owner_group_id) WHERE scope = 'team';
CREATE INDEX templates_author ON templates (author_id) WHERE scope = 'team';

-- The groups that may use a team template, all of its versions alike.
CREATE TABLE team_template_groups (
    template_id text NOT NULL,
    group_id    uuid NOT NULL REFERENCES groups (id) ON DELETE CASCADE,
    PRIMARY KEY (template_id, group_id)
);
CREATE INDEX team_template_groups_group ON team_template_groups (group_id);

-- One publishing of a team template version, from the copy of the igloo to the
-- answer of the groups' owners. The leader works on one at a time.
CREATE TABLE template_publishes (
    id             uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    created_at     timestamptz NOT NULL DEFAULT now(),
    requested_by   uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    igloo_id       uuid        REFERENCES igloos (id) ON DELETE SET NULL,
    igloo_name     text        NOT NULL,
    template_id    text        NOT NULL CHECK (template_id LIKE 'team-%'),
    -- Whether the template exists already, and this is its next version.
    next_version   boolean     NOT NULL,
    version        text        NOT NULL DEFAULT '', -- once it is published
    name           text        NOT NULL,
    description    text        NOT NULL DEFAULT '',
    version_note   text        NOT NULL DEFAULT '',
    keep_work      boolean     NOT NULL,
    owner_group_id uuid        REFERENCES groups (id) ON DELETE SET NULL,
    based_on_template_id text  NOT NULL,
    based_on_version     text  NOT NULL,
    -- templates.publish_team of its author when they asked.
    mode           text        NOT NULL CHECK (mode IN ('owner_approval', 'auto')),
    status         text        NOT NULL DEFAULT 'queued'
                   CHECK (status IN ('queued', 'copying', 'cleaning', 'packing', 'scanning', 'waiting', 'published', 'denied', 'withdrawn', 'failed')),
    status_at      timestamptz NOT NULL DEFAULT now(),
    detail         text        NOT NULL DEFAULT '', -- why it failed, or why owners decide although the mode is auto
    ended_at       timestamptz,
    -- How often the work was begun: a server that stops cuts it short.
    tries          smallint    NOT NULL DEFAULT 0,
    -- The copy that is cleaned. All of these are cleared once it is deleted.
    node             text        NOT NULL DEFAULT '',
    copy_vmid        integer,
    ip               inet,
    mac              macaddr,
    booted_at        timestamptz, -- it may enrol from then, for ten minutes
    cert_fingerprint text        NOT NULL DEFAULT '',
    control_sealed   bytea,
    -- The container that becomes the template, and what its igloos enrol with.
    template_vmid  integer,
    enrol_key_hash bytea,
    disk_gb        integer     NOT NULL DEFAULT 0,
    -- What its approvers read.
    clean_json     jsonb,
    manifest_json  jsonb,
    sbom_json      jsonb,
    vuln_summary_json jsonb,
    scan_problem   text        NOT NULL DEFAULT '',
    scanned_at     timestamptz,
    CHECK ((ended_at IS NOT NULL) = (status IN ('published', 'denied', 'withdrawn', 'failed')))
);
-- An igloo is published from once at a time.
CREATE UNIQUE INDEX template_publishes_igloo ON template_publishes (igloo_id) WHERE ended_at IS NULL;
CREATE INDEX template_publishes_open ON template_publishes (status, created_at) WHERE ended_at IS NULL;
CREATE INDEX template_publishes_by ON template_publishes (requested_by);
CREATE INDEX template_publishes_template ON template_publishes (template_id);

-- The groups a version is to be shared with. An owner of each answers.
CREATE TABLE template_publish_groups (
    publish_id uuid        NOT NULL REFERENCES template_publishes (id) ON DELETE CASCADE,
    group_id   uuid        NOT NULL REFERENCES groups (id) ON DELETE CASCADE,
    decision   text        NOT NULL DEFAULT '' CHECK (decision IN ('', 'approved', 'denied')),
    decided_by uuid        REFERENCES users (id) ON DELETE SET NULL,
    decided_at timestamptz,
    reason     text        NOT NULL DEFAULT '',
    PRIMARY KEY (publish_id, group_id)
);
CREATE INDEX template_publish_groups_group ON template_publish_groups (group_id);

-- Naming rules may name team templates too.
ALTER TABLE naming_rules
    DROP CONSTRAINT naming_rules_applies_to_check,
    ADD CONSTRAINT naming_rules_applies_to_check CHECK (applies_to IN ('repo', 'project', 'igloo', 'site', 'template'));

-- A team template's disk is billed to the group it belongs to, so usage rows
-- may have no person (spec §12.16).
ALTER TABLE usage_samples ALTER COLUMN user_id DROP NOT NULL;
ALTER TABLE usage_hourly ALTER COLUMN user_id DROP NOT NULL;

-- Access reviews ask the owners of its group whether it is still needed (spec
-- §13.3).
ALTER TABLE access_review_items
    DROP CONSTRAINT access_review_items_subject_type_check,
    ADD CONSTRAINT access_review_items_subject_type_check CHECK (subject_type IN
        ('membership', 'external_member', 'override', 'grant', 'role_assignment', 'barrier_crossing', 'pending_member', 'data_grant', 'site', 'team_template'));

-- +goose Down
DELETE FROM access_review_items WHERE subject_type = 'team_template';
ALTER TABLE access_review_items
    DROP CONSTRAINT access_review_items_subject_type_check,
    ADD CONSTRAINT access_review_items_subject_type_check CHECK (subject_type IN
        ('membership', 'external_member', 'override', 'grant', 'role_assignment', 'barrier_crossing', 'pending_member', 'data_grant', 'site'));
DELETE FROM usage_hourly WHERE user_id IS NULL;
DELETE FROM usage_samples WHERE user_id IS NULL;
ALTER TABLE usage_hourly ALTER COLUMN user_id SET NOT NULL;
ALTER TABLE usage_samples ALTER COLUMN user_id SET NOT NULL;
DELETE FROM naming_rules WHERE applies_to = 'template';
ALTER TABLE naming_rules
    DROP CONSTRAINT naming_rules_applies_to_check,
    ADD CONSTRAINT naming_rules_applies_to_check CHECK (applies_to IN ('repo', 'project', 'igloo', 'site'));
DROP TABLE template_publish_groups;
DROP TABLE template_publishes;
DROP TABLE team_template_groups;
DELETE FROM templates WHERE scope = 'team';
ALTER TABLE templates
    DROP CONSTRAINT templates_team,
    DROP COLUMN rescanned_at,
    DROP COLUMN container_gone_at,
    DROP COLUMN deleted_at,
    DROP COLUMN disk_gb,
    DROP COLUMN status_note,
    DROP COLUMN version_note,
    DROP COLUMN based_on_version,
    DROP COLUMN based_on_template_id,
    DROP COLUMN author_groups,
    DROP COLUMN author_id,
    DROP COLUMN owner_group_id,
    DROP COLUMN scope;
