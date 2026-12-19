-- +goose Up
-- Egress sets (spec §7.6): named domain lists admins manage, which policies
-- give through network.egress_sets and igloos in allowlist mode may reach.
CREATE TABLE egress_sets (
    -- The id policies and igloo settings name, such as python-docs.
    id            text        PRIMARY KEY CHECK (id ~ '^[a-z0-9][a-z0-9-]{0,62}[a-z0-9]$'),
    name          text        NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    description   text        NOT NULL DEFAULT '' CHECK (length(description) <= 500),
    -- host or host:port; a host alone means 443 (§7.5).
    domains       text[]      NOT NULL DEFAULT '{}',
    owner_id      uuid        REFERENCES users (id) ON DELETE SET NULL,
    review_due_at date        NOT NULL,
    version       integer     NOT NULL DEFAULT 1,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX egress_sets_name ON egress_sets (lower(name));

-- +goose Down
DROP TABLE egress_sets;
