-- Graphics cards (spec §12.17): the cards iglu-hostd finds on each node, which
-- igloo holds which, and the driver a GPU template was built for.

-- +goose Up
CREATE TABLE gpus (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    node         text        NOT NULL,
    pci_address  text        NOT NULL,
    model        text        NOT NULL DEFAULT '',
    memory_gb    integer     NOT NULL DEFAULT 0,
    -- The version of the node's NVIDIA driver, which a container's own copy
    -- must equal; empty while a card is kept for virtual machines.
    driver       text        NOT NULL DEFAULT '',
    mig_capable  boolean     NOT NULL DEFAULT false,
    -- What an admin uses it for; off until one chooses.
    mode         text        NOT NULL DEFAULT 'off' CHECK (mode IN ('off', 'shared', 'dedicated', 'mig')),
    -- The size of its slices, the sizes it can have, and the slices it has:
    -- [{"id": "1", "profile": "3g.20gb", "memory_mb": 19968}].
    mig_profile  text        NOT NULL DEFAULT '',
    mig_profiles text[]      NOT NULL DEFAULT '{}',
    slices_json  jsonb       NOT NULL DEFAULT '[]',
    state        text        NOT NULL DEFAULT 'ready' CHECK (state IN ('ready', 'not_ready', 'missing')),
    state_reason text        NOT NULL DEFAULT '',
    seen_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (node, pci_address)
);

-- A card, or a slice of one, given to an igloo at its start.
CREATE TABLE gpu_allocations (
    gpu_id       uuid        NOT NULL REFERENCES gpus (id) ON DELETE CASCADE,
    igloo_id     uuid        NOT NULL REFERENCES igloos (id) ON DELETE CASCADE,
    slice        text        NOT NULL DEFAULT '',
    allocated_at timestamptz NOT NULL DEFAULT now(),
    -- Since when it holds more of a shared card's memory than its share.
    over_since   timestamptz,
    PRIMARY KEY (gpu_id, slice, igloo_id)
);
CREATE INDEX gpu_allocations_igloo ON gpu_allocations (igloo_id);

-- An igloo that has stopped gives its cards back, whatever stopped it. One in
-- error, or under review, may still run.
-- +goose StatementBegin
CREATE FUNCTION gpus_back() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM gpu_allocations WHERE igloo_id = NEW.id;
    NEW.gpu_json = '{}';
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER gpus_back BEFORE UPDATE OF status ON igloos FOR EACH ROW
    WHEN (NEW.status IN ('stopped', 'saved', 'archived') AND OLD.status <> NEW.status) EXECUTE FUNCTION gpus_back();

-- The NVIDIA driver version inside a container template; empty without one.
ALTER TABLE templates ADD COLUMN gpu_driver text NOT NULL DEFAULT '';

-- The GPU a queued request waits for, such as "shared Tesla T4"; empty when it
-- waits for anything else. Requests that ask for no GPU do not queue behind it.
ALTER TABLE igloos ADD COLUMN wait_gpu text NOT NULL DEFAULT '';

-- How much of its GPUs' memory an igloo used in a minute, as a percentage; null
-- where nobody could say.
ALTER TABLE usage_samples ADD COLUMN gpu_memory_used real;

-- Until now an igloo took what its owner's policy allowed, which gave it
-- nothing. From here on the setting asks for a card, so nobody has asked yet.
UPDATE igloos SET settings_json = settings_json || '{"gpu.mode": "none", "gpu.models": [], "gpu.max_per_igloo": 0}'
WHERE coalesce(settings_json->>'gpu.mode', 'none') <> 'none';

-- +goose Down
ALTER TABLE usage_samples DROP COLUMN gpu_memory_used;
ALTER TABLE igloos DROP COLUMN wait_gpu;
ALTER TABLE templates DROP COLUMN gpu_driver;
DROP TRIGGER gpus_back ON igloos;
DROP FUNCTION gpus_back;
DROP TABLE gpu_allocations;
DROP TABLE gpus;
