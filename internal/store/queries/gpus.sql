-- name: UpsertGPU :exec
-- A card as iglu-hostd found it (spec §12.17). What only the NVIDIA driver can
-- say stays as it was while vfio-pci holds the card.
INSERT INTO gpus (node, pci_address, model, memory_gb, driver, mig_capable, mig_profiles, slices_json, state, state_reason)
VALUES (@node, @pci_address, @model, @memory_gb, @driver, @mig_capable, @mig_profiles::text[], @slices_json, @state, @state_reason)
ON CONFLICT (node, pci_address) DO UPDATE SET
    model = CASE WHEN excluded.model = '' OR excluded.memory_gb = 0 AND gpus.memory_gb > 0 THEN gpus.model ELSE excluded.model END,
    memory_gb = CASE WHEN excluded.memory_gb = 0 THEN gpus.memory_gb ELSE excluded.memory_gb END,
    driver = excluded.driver, mig_capable = excluded.mig_capable OR excluded.memory_gb = 0 AND gpus.mig_capable,
    mig_profiles = CASE WHEN excluded.mig_profiles = '{}' THEN gpus.mig_profiles ELSE excluded.mig_profiles END,
    slices_json = excluded.slices_json, state = excluded.state, state_reason = excluded.state_reason, seen_at = now();

-- name: MissGPUs :exec
-- The node no longer has the cards other than @found.
UPDATE gpus SET state = 'missing', state_reason = 'The node does not have this card any more.', slices_json = '[]'
WHERE node = @node AND state <> 'missing' AND NOT pci_address = ANY(@found::text[]);

-- name: UnreadyGPUs :execrows
-- A node whose iglu-hostd does not answer can give no igloo a card.
UPDATE gpus SET state = 'not_ready', state_reason = @state_reason WHERE node = @node AND state = 'ready' AND mode <> 'off';

-- name: GPUs :many
SELECT * FROM gpus ORDER BY node, pci_address;

-- name: GPUHolders :many
-- Which igloos hold which cards and slices (spec §12.17). The database takes them
-- back when an igloo has stopped (trigger gpus_back).
SELECT a.gpu_id, a.slice, a.allocated_at, a.over_since, i.id AS igloo_id, i.name, i.vmid, i.status, i.owner_id, u.display_name AS owner_name
FROM gpu_allocations a JOIN igloos i ON i.id = a.igloo_id JOIN users u ON u.id = i.owner_id
ORDER BY a.allocated_at, i.id;

-- name: RunningGPUIgloos :many
-- The igloos whose agents can say how busy their GPUs are.
SELECT id, ip, agent_cert_fingerprint, agent_control_sealed FROM igloos WHERE status = 'running' AND gpu_json <> '{}' ORDER BY id;

-- name: LockGPU :one
SELECT * FROM gpus WHERE id = @id FOR UPDATE;

-- name: SetGPUMode :exec
-- What an admin uses a card for. The next look at the node carries it out.
UPDATE gpus SET mode = @mode, mig_profile = @mig_profile, state = @state, state_reason = @state_reason WHERE id = @id;

-- name: SetGPUReason :exec
-- Why a card that is not ready could not be made so.
UPDATE gpus SET state_reason = @state_reason WHERE node = @node AND pci_address = @pci_address AND state = 'not_ready';

-- name: ReleaseGPUs :exec
-- An igloo gives back its cards, before it starts with others or without.
WITH gone AS (DELETE FROM gpu_allocations WHERE igloo_id = @igloo_id)
UPDATE igloos SET gpu_json = '{}' WHERE id = @igloo_id AND gpu_json <> '{}';

-- name: AllocateGPU :exec
INSERT INTO gpu_allocations (gpu_id, igloo_id, slice, allocated_at) VALUES (@gpu_id, @igloo_id, @slice, @allocated_at);

-- name: SetIglooGPU :exec
-- What usage, quotas and the console count an igloo's GPUs by.
UPDATE igloos SET gpu_json = @gpu_json WHERE id = @id;

-- name: GPUsOfIgloo :many
SELECT g.node, g.pci_address, a.slice FROM gpu_allocations a JOIN gpus g ON g.id = a.gpu_id
WHERE a.igloo_id = @igloo_id ORDER BY g.pci_address, a.slice;

-- name: SetGPUOver :exec
-- Since when an igloo holds more than its share of a card's memory, or null.
UPDATE gpu_allocations SET over_since = sqlc.narg(over_since) WHERE gpu_id = @gpu_id AND igloo_id = @igloo_id;
