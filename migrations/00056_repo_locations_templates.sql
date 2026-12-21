-- +goose Up
-- Where new repositories are made, and what they start from (spec §10.1).
-- Policies name both in projects.repo_locations and projects.repo_templates.
CREATE TABLE repo_locations (
    id                   text        PRIMARY KEY CHECK (id ~ '^[a-z0-9][a-z0-9-]{0,62}[a-z0-9]$'),
    name                 text        NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    provider             text        NOT NULL CHECK (provider IN ('azure_devops', 'github')),
    org                  text        NOT NULL CHECK (length(org) BETWEEN 1 AND 100),
    -- Azure DevOps only: the project new repositories go in.
    ado_project          text        NOT NULL DEFAULT '' CHECK (length(ado_project) <= 100),
    -- GitHub only: a team added to each new repository.
    github_team_slug     text        NOT NULL DEFAULT '' CHECK (length(github_team_slug) <= 100),
    default_visibility   text        NOT NULL DEFAULT 'private' CHECK (default_visibility IN ('private', 'internal')),
    allowed_visibilities text[]      NOT NULL DEFAULT '{private}' CHECK (allowed_visibilities <@ ARRAY['private', 'internal']),
    default_branch       text        NOT NULL DEFAULT 'main' CHECK (length(default_branch) BETWEEN 1 AND 100),
    -- Branch protection profiles are P2; the column waits for them.
    branch_protection_profile_id text NOT NULL DEFAULT '',
    description          text        NOT NULL DEFAULT '' CHECK (length(description) <= 500),
    enabled              boolean     NOT NULL DEFAULT true,
    version              integer     NOT NULL DEFAULT 1,
    created_at           timestamptz NOT NULL DEFAULT now(),
    updated_at           timestamptz NOT NULL DEFAULT now(),
    CHECK (default_visibility = ANY (allowed_visibilities)),
    CHECK ((provider = 'azure_devops') = (ado_project <> '')),
    CHECK (provider = 'github' OR github_team_slug = '')
);
CREATE UNIQUE INDEX repo_locations_name ON repo_locations (lower(name));

CREATE TABLE repo_templates (
    id                       text        PRIMARY KEY CHECK (id ~ '^[a-z0-9][a-z0-9-]{0,62}[a-z0-9]$'),
    name                     text        NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    description              text        NOT NULL DEFAULT '' CHECK (length(description) <= 500),
    source                   text        NOT NULL CHECK (source IN ('builtin', 'upload', 'template_repo')),
    -- builtin: the starter's id; template_repo: owner/repo on GitHub or
    -- org/project/repo on Azure DevOps; upload: empty.
    ref                      text        NOT NULL DEFAULT '' CHECK (length(ref) <= 300),
    -- Names such as project, rendered from {{project}} in files and file names.
    placeholders             text[]      NOT NULL DEFAULT '{}',
    suggested_igloo_template text        NOT NULL DEFAULT '',
    enabled                  boolean     NOT NULL DEFAULT true,
    version                  integer     NOT NULL DEFAULT 1,
    created_at               timestamptz NOT NULL DEFAULT now(),
    updated_at               timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX repo_templates_name ON repo_templates (lower(name));

INSERT INTO repo_templates (id, name, description, source, ref, placeholders, suggested_igloo_template) VALUES
    ('blank', 'Blank', 'A README and a .gitignore.', 'builtin', 'blank', '{project,owner_name,year}', 'python-data'),
    ('python-package', 'Python package', 'pyproject with uv, a src layout, tests and pre-commit with the firm code-quality profile.', 'builtin', 'python-package', '{project,owner_name,year}', 'python-data'),
    ('data-analysis', 'Data analysis', 'A notebooks folder, a data folder kept out of git and a data-source snippet.', 'builtin', 'data-analysis', '{project,owner_name,year}', 'python-data'),
    ('streamlit-app', 'Streamlit app', 'app.py and an .iglu.yml with a site entry.', 'builtin', 'streamlit-app', '{project,owner_name,year}', 'python-data'),
    ('fastapi-service', 'FastAPI service', 'A small FastAPI service with tests.', 'builtin', 'fastapi-service', '{project,owner_name,year}', 'python-data'),
    ('react-vite', 'React + Vite app', 'A React app built with Vite.', 'builtin', 'react-vite', '{project,owner_name,year}', 'base');

-- +goose Down
DROP TABLE repo_templates;
DROP TABLE repo_locations;
