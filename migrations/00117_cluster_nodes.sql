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
    -- Of those, the ones every node reaches, and the templates on the node:
    -- what placement needs to know where a clone or a move can go.
    ADD COLUMN shared_storage_ids text[] NOT NULL DEFAULT '{}',
    ADD COLUMN template_vmids integer[] NOT NULL DEFAULT '{}',
    ADD COLUMN last_seen timestamptz;

-- Labels a node must carry to run igloos of a template (spec §15.3).
ALTER TABLE templates ADD COLUMN node_labels text[] NOT NULL DEFAULT '{}' CHECK (cardinality(node_labels) <= 20);

-- +goose Down
ALTER TABLE capacity_nodes DROP COLUMN state, DROP COLUMN state_reason, DROP COLUMN state_at,
    DROP COLUMN labels, DROP COLUMN gpus, DROP COLUMN storage_ids, DROP COLUMN shared_storage_ids,
    DROP COLUMN template_vmids, DROP COLUMN last_seen;
ALTER TABLE templates DROP COLUMN node_labels;
