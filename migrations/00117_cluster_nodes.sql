-- +goose Up
-- Admin → Cluster (spec §15.3): what admins set on each node, kept beside
-- what the capacity sampler reads. Offline is not stored: a node is offline
-- once it has not been seen online for 2 minutes.
ALTER TABLE capacity_nodes
    ADD COLUMN state text NOT NULL DEFAULT 'active' CHECK (state IN ('active', 'draining', 'maintenance')),
    ADD COLUMN state_reason text NOT NULL DEFAULT '' CHECK (length(state_reason) <= 500),
    ADD COLUMN state_at timestamptz,
    ADD COLUMN labels text[] NOT NULL DEFAULT '{}' CHECK (cardinality(labels) <= 20),
    ADD COLUMN gpus integer NOT NULL DEFAULT 0 CHECK (gpus BETWEEN 0 AND 64),
    ADD COLUMN storage_ids text[] NOT NULL DEFAULT '{}',
    ADD COLUMN last_seen timestamptz;

-- +goose Down
ALTER TABLE capacity_nodes DROP COLUMN state, DROP COLUMN state_reason, DROP COLUMN state_at,
    DROP COLUMN labels, DROP COLUMN gpus, DROP COLUMN storage_ids, DROP COLUMN last_seen;
