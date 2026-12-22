-- The source-control providers an igloo's repositories come from, so network
-- mode "none" reaches only their hosts (spec §7.5). Set when the igloo is made
-- and added to by each clone.

-- +goose Up
ALTER TABLE igloos ADD COLUMN scm_providers text[] NOT NULL DEFAULT '{}';

-- What existing igloos were made with or have cloned since, following a move to
-- the igloos their work folders came from.
WITH RECURSIVE came_from AS (
    SELECT id, id AS source, moved_from FROM igloos
    UNION
    SELECT c.id, i.id, i.moved_from FROM came_from c JOIN igloos i ON i.id = c.moved_from
), used AS (
    SELECT c.id, r->>'provider' AS provider
    FROM came_from c JOIN igloos i ON i.id = c.source, jsonb_array_elements(i.repo_refs_json) r
    UNION
    SELECT c.id, e.data_json->>'provider'
    FROM came_from c JOIN igloo_events e ON e.igloo_id = c.source AND e.kind IN ('clone.done', 'clone.failed')
)
UPDATE igloos i SET scm_providers = u.providers
FROM (SELECT id, array_agg(DISTINCT provider) AS providers FROM used WHERE provider IS NOT NULL GROUP BY id) u
WHERE i.id = u.id;

-- +goose Down
ALTER TABLE igloos DROP COLUMN scm_providers;
