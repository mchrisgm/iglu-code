-- +goose Up
-- Code-quality profiles (spec §12.21): the firm's ruff and prettier configs
-- and which pre-commit checks igloos run. Iglu writes every check as a
-- local hook from its own catalogue (internal/codequality), so a profile
-- names checks rather than holding hook YAML (D-443). Policies choose one
-- with code_quality.profile; empty means the firm default, "firm".
CREATE TABLE code_quality_profiles (
    id          text        PRIMARY KEY CHECK (id ~ '^[a-z0-9][a-z0-9-]{0,62}[a-z0-9]$'),
    name        text        NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    description text        NOT NULL DEFAULT '' CHECK (length(description) <= 500),
    hooks       text[]      NOT NULL DEFAULT '{}',
    max_file_kb integer     NOT NULL DEFAULT 5120 CHECK (max_file_kb BETWEEN 1 AND 1048576),
    ruff_toml   text        NOT NULL DEFAULT '' CHECK (length(ruff_toml) <= 65536),
    prettierrc  text        NOT NULL DEFAULT '{}' CHECK (length(prettierrc) <= 65536),
    version     integer     NOT NULL DEFAULT 1,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX code_quality_profiles_name ON code_quality_profiles (lower(name));

INSERT INTO code_quality_profiles (id, name, description, hooks, ruff_toml, prettierrc) VALUES (
    'firm', 'Firm default', 'Every check, files over 5 MB blocked.',
    '{ruff-check,ruff-format,prettier,nbstripout,gitleaks,end-of-file-fixer,trailing-whitespace,check-yaml,check-json,check-toml,check-merge-conflict,check-added-large-files}',
    E'line-length = 100\n\n[lint]\nselect = ["E", "F", "I", "B"]\n',
    E'{\n  "printWidth": 100\n}\n');

-- +goose Down
DROP TABLE code_quality_profiles;
