-- name: EndAgentRollout :exec
-- A newer agent takes over from the rollout under way (spec §15.4).
UPDATE agent_rollouts SET completed_at = now() WHERE completed_at IS NULL;

-- name: StartAgentRollout :exec
INSERT INTO agent_rollouts (version, started_by) VALUES (@version, @started_by);

-- name: AgentRollouts :many
-- Every rollout with how many igloos it reached, newest first. first_at is the
-- first igloo of the stage it is in.
SELECT ro.version, ro.stage, ro.started_at, ro.stage_at, ro.paused_reason, ro.paused_at, ro.completed_at,
       coalesce(u.display_name, '')::text AS started_by,
       count(ri.igloo_id) FILTER (WHERE ri.ok)::int AS updated,
       count(ri.igloo_id) FILTER (WHERE NOT ri.ok)::int AS failed,
       count(ri.igloo_id) FILTER (WHERE ri.ok IS NULL)::int AS waiting,
       min(ri.at) FILTER (WHERE ri.at >= ro.stage_at)::timestamptz AS first_at
FROM agent_rollouts ro
LEFT JOIN users u ON u.id = ro.started_by
LEFT JOIN agent_rollout_igloos ri ON ri.version = ro.version
GROUP BY ro.version, u.display_name
ORDER BY ro.started_at DESC, ro.version;

-- name: AgentRolloutFailures :many
-- The igloos where a rollout failed, newest first.
SELECT i.id, i.name, i.owner_id, o.display_name AS owner_name, ri.at, ri.error
FROM agent_rollout_igloos ri JOIN igloos i ON i.id = ri.igloo_id JOIN users o ON o.id = i.owner_id
WHERE ri.version = @version AND NOT ri.ok
ORDER BY ri.at DESC, i.id LIMIT 50;

-- name: AgentRolloutSent :many
-- The igloos that were sent the new agent and have not been heard as it.
SELECT ri.igloo_id, ri.from_version, ri.at, i.status FROM agent_rollout_igloos ri JOIN igloos i ON i.id = ri.igloo_id
WHERE ri.version = @version AND ri.ok IS NULL ORDER BY ri.at;

-- name: AgentsToUpdate :many
-- The running igloos a rollout has not reached whose agent can update
-- itself, in an order of the rollout's own, so that not the same people are first
-- each time. One that had the new agent and went back to an earlier disk is
-- due again.
SELECT i.id, i.agent_version, i.workspace_kind FROM igloos i
WHERE i.status = 'running' AND i.agent_protocol >= @protocol AND i.agent_version <> '' AND i.agent_version <> @version::text
  AND NOT EXISTS (SELECT 1 FROM agent_rollout_igloos ri WHERE ri.version = @version::text AND ri.igloo_id = i.id AND ri.ok IS NOT TRUE)
ORDER BY md5(i.id::text || @version::text);

-- name: ReachIgloo :exec
-- Before the igloo is told, so that it is looked after should this server
-- stop; and again once it has the new agent, which starts then.
INSERT INTO agent_rollout_igloos (version, igloo_id, from_version) VALUES (@version, @igloo_id, @from_version)
ON CONFLICT (version, igloo_id) DO UPDATE SET at = now(), ok = NULL;

-- name: UnreachIgloo :exec
-- The igloo was busy, or it stopped before its new agent answered: it is due again.
DELETE FROM agent_rollout_igloos WHERE version = @version AND igloo_id = @igloo_id;

-- name: RecordAgentUpdate :exec
UPDATE agent_rollout_igloos SET ok = @ok::boolean, error = @error WHERE version = @version AND igloo_id = @igloo_id;

-- name: SetAgentRolloutStage :exec
UPDATE agent_rollouts SET stage = @stage, stage_at = now() WHERE version = @version;

-- name: PauseAgentRollout :execrows
UPDATE agent_rollouts SET paused_reason = @reason, paused_at = CASE WHEN @automatic::boolean THEN now() END
WHERE version = @version AND completed_at IS NULL AND paused_reason = '';

-- name: ResumeAgentRollout :execrows
-- Resumes a paused rollout. Its failed igloos are tried again and the
-- stage starts over.
WITH retried AS (
    DELETE FROM agent_rollout_igloos d WHERE d.version = @version::text AND NOT d.ok
)
UPDATE agent_rollouts ro SET paused_reason = '', paused_at = NULL, stage_at = now()
WHERE ro.version = @version::text AND ro.completed_at IS NULL AND ro.paused_reason <> '';

-- name: StoppedRollout :one
-- The rollout under way that Iglu paused by itself, for the alert.
SELECT ro.version, ro.paused_reason, ro.paused_at::timestamptz AS paused_at,
       (SELECT count(*) FROM agent_rollout_igloos ri WHERE ri.version = ro.version AND NOT ri.ok)::int AS failed
FROM agent_rollouts ro WHERE ro.completed_at IS NULL AND ro.paused_at IS NOT NULL;

-- name: SetHostd :exec
-- What a node's iglu-hostd is, and why it could not be updated.
UPDATE capacity_nodes SET hostd_version = @version, hostd_error = @error WHERE node = @node;

-- name: FeatureFlags :many
-- What admins chose for feature flags, and who last did.
SELECT f.key, f.channel_states_json, f.updated_at, coalesce(u.display_name, '')::text AS updated_by
FROM feature_flags f LEFT JOIN users u ON u.id = f.updated_by;

-- name: SetFeatureFlag :exec
INSERT INTO feature_flags (key, channel_states_json, updated_by) VALUES (@key, @channel_states_json, @updated_by)
ON CONFLICT (key) DO UPDATE SET channel_states_json = excluded.channel_states_json, updated_by = excluded.updated_by, updated_at = now();

-- name: SaveUpgradeCheck :exec
-- What `iglu-admin upgrade check` of a release found.
INSERT INTO upgrade_checks (version, report_json) VALUES (@version, @report_json)
ON CONFLICT (version) DO UPDATE SET report_json = excluded.report_json, checked_at = now();

-- name: LatestUpgradeCheck :one
SELECT report_json FROM upgrade_checks ORDER BY checked_at DESC LIMIT 1;

-- name: UpgradeTemplates :many
-- The templates new igloos can be made from, with the agent each was built
-- with and the oldest protocol igloos with that agent speak; -1 when none say.
SELECT t.id, t.version, t.agent_version,
       coalesce((SELECT min(i.agent_protocol) FROM igloos i WHERE i.agent_version = t.agent_version AND i.agent_version <> ''), -1)::int AS protocol
FROM templates t WHERE t.status <> 'blocked' AND t.deleted_at IS NULL ORDER BY t.id, t.version;

-- name: UpgradeNodes :many
SELECT node, hostd_version FROM capacity_nodes WHERE hostd_version <> '' ORDER BY node;

-- name: BeginUpgrade :one
INSERT INTO upgrades (host, from_version, version) VALUES (@host, @from_version, @version) RETURNING id;

-- name: EndUpgrade :exec
UPDATE upgrades SET state = @state, detail = @detail, ended_at = now() WHERE id = @id;

-- name: AskForBundle :one
-- Asks the server that leads for a configuration bundle before an upgrade.
UPDATE upgrades SET bundle_asked_at = now() WHERE id = @id RETURNING bundle_asked_at;

-- name: BundleAsked :one
-- When an upgrade last asked for a configuration bundle.
SELECT coalesce(max(bundle_asked_at), '-infinity')::timestamptz AS at FROM upgrades;

-- name: Upgrades :many
SELECT * FROM upgrades ORDER BY id DESC LIMIT 20;

-- name: ReplaceServer :exec
-- From here on the upgrade changes what its host runs.
UPDATE upgrades SET state = 'running' WHERE id = @id;

-- name: LastUpgrade :one
-- The last one that changed what a host runs.
SELECT * FROM upgrades WHERE host = @host AND state NOT IN ('preparing', 'called_off') ORDER BY id DESC LIMIT 1;
