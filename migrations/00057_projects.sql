-- +goose Up
-- Projects (spec §10.1): a light grouping of repositories, igloos and the
-- sites those igloos host, owned by one person and shared with collaborators.
CREATE TABLE projects (
    id          uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    name        text        NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    slug        text        NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9][a-z0-9-]{0,62}[a-z0-9]$'),
    description text        NOT NULL DEFAULT '' CHECK (length(description) <= 500),
    owner_id    uuid        NOT NULL REFERENCES users (id),
    -- The group the project was made for, which {group} names.
    group_id    uuid        REFERENCES groups (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    archived_at timestamptz
);
CREATE INDEX projects_owner ON projects (owner_id);

-- The repositories a project links. Access to each is still decided by
-- the provider; Iglu keeps where it is, not a copy.
CREATE TABLE project_repos (
    project_id uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    provider   text        NOT NULL CHECK (provider IN ('azure_devops', 'github')),
    full_name  text        NOT NULL CHECK (length(full_name) BETWEEN 3 AND 300),
    web_url    text        NOT NULL DEFAULT '',
    clone_url  text        NOT NULL DEFAULT '',
    -- True when Iglu made the repository for the project.
    created    boolean     NOT NULL DEFAULT false,
    added_by   uuid        REFERENCES users (id) ON DELETE SET NULL,
    added_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, provider, full_name)
);

CREATE TABLE project_members (
    project_id uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    added_by   uuid        REFERENCES users (id) ON DELETE SET NULL,
    added_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, user_id)
);
CREATE INDEX project_members_user ON project_members (user_id);

ALTER TABLE igloos ADD COLUMN project_id uuid REFERENCES projects (id) ON DELETE SET NULL;
CREATE INDEX igloos_project ON igloos (project_id) WHERE project_id IS NOT NULL;

-- +goose Down
ALTER TABLE igloos DROP COLUMN project_id;
DROP TABLE project_members;
DROP TABLE project_repos;
DROP TABLE projects;
