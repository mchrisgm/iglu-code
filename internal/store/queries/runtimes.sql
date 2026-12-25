-- name: Runtimes :many
-- The runtime catalogue with the igloos that use each version (spec §12.22).
SELECT r.lang, r.version, r.status, r.artifact_ref, r.sha256, r.signature_ok, r.eol_date, r.notes,
       r.published_at, r.published_by, r.change_request_id, r.blocked_at, r.created_at, r.scan_json, r.scanned_at,
       r.windows_sha256, r.windows_signature_ok, r.windows_scan_json, r.windows_scanned_at, r.windows_published_at,
       (SELECT count(*) FROM igloo_runtimes ir WHERE ir.lang = r.lang AND ir.version = r.version) AS igloos
FROM runtimes r ORDER BY r.lang, r.created_at, r.version;

-- name: SetRuntimeStatus :one
-- Publishing (a move to current or supported while a build is not published)
-- records who and when, and publishes the builds there are; the grace period of
-- a blocked version counts from when it was first blocked.
UPDATE runtimes r SET status = @status,
    published_at = CASE WHEN was.linux AND @status IN ('current', 'supported') THEN now() ELSE r.published_at END,
    windows_published_at = CASE WHEN was.windows AND @status IN ('current', 'supported') THEN now() ELSE r.windows_published_at END,
    published_by = CASE WHEN (was.linux OR was.windows) AND @status IN ('current', 'supported') THEN sqlc.narg(by)::uuid ELSE r.published_by END,
    blocked_at = CASE WHEN @status = 'blocked' THEN coalesce(r.blocked_at, now()) END
FROM (SELECT status, published_at IS NULL AND (artifact_ref <> '' OR windows_sha256 = '') AS linux,
          windows_published_at IS NULL AND windows_sha256 <> '' AS windows
      FROM runtimes WHERE lang = @lang AND version = @version FOR UPDATE) was
WHERE r.lang = @lang AND r.version = @version
RETURNING was.status AS was, (was.linux OR was.windows)::boolean AS unpublished;

-- name: UpsertRuntime :exec
-- Adds a version to the catalogue, unpublished, or refreshes its artifact.
INSERT INTO runtimes (lang, version, artifact_ref, sha256, signature_ok, eol_date, notes, scan_json, scanned_at)
VALUES (@lang, @version, @artifact_ref, @sha256, @signature_ok, sqlc.narg(eol_date), @notes, sqlc.narg(scan_json),
    CASE WHEN sqlc.narg(scan_json)::jsonb IS NULL THEN NULL ELSE now() END)
ON CONFLICT (lang, version) DO UPDATE SET artifact_ref = EXCLUDED.artifact_ref, sha256 = EXCLUDED.sha256,
    signature_ok = EXCLUDED.signature_ok, eol_date = EXCLUDED.eol_date, notes = EXCLUDED.notes,
    scan_json = EXCLUDED.scan_json, scanned_at = EXCLUDED.scanned_at;

-- name: ImportRuntime :execrows
-- Adds an imported version, unpublished, or replaces the artifact of one
-- not yet published; a published version keeps its artifact (no row).
INSERT INTO runtimes (lang, version, artifact_ref, sha256, signature_ok, eol_date, notes, scan_json, scanned_at)
VALUES (@lang, @version, @artifact_ref, @sha256, @signature_ok, sqlc.narg(eol_date), @notes, @scan_json, now())
ON CONFLICT (lang, version) DO UPDATE SET artifact_ref = EXCLUDED.artifact_ref, sha256 = EXCLUDED.sha256,
    signature_ok = EXCLUDED.signature_ok, eol_date = EXCLUDED.eol_date, notes = EXCLUDED.notes,
    scan_json = EXCLUDED.scan_json, scanned_at = EXCLUDED.scanned_at
WHERE runtimes.published_at IS NULL;

-- name: ImportWindowsRuntime :execrows
-- ImportRuntime for a version's Windows build. What the catalogue already says
-- of the version stays, unless the import says something else.
INSERT INTO runtimes (lang, version, windows_sha256, windows_signature_ok, eol_date, notes, windows_scan_json, windows_scanned_at)
VALUES (@lang, @version, @sha256, @signature_ok, sqlc.narg(eol_date), @notes, @scan_json, now())
ON CONFLICT (lang, version) DO UPDATE SET windows_sha256 = EXCLUDED.windows_sha256, windows_signature_ok = EXCLUDED.windows_signature_ok,
    eol_date = coalesce(EXCLUDED.eol_date, runtimes.eol_date), notes = coalesce(nullif(EXCLUDED.notes, ''), runtimes.notes),
    windows_scan_json = EXCLUDED.windows_scan_json, windows_scanned_at = EXCLUDED.windows_scanned_at
WHERE runtimes.windows_published_at IS NULL;

-- name: AddRuntimeMetadata :execrows
-- A version known from a configuration bundle: unpublished, with no artifact
-- until an admin imports it (spec §13.4).
INSERT INTO runtimes (lang, version, artifact_ref, sha256, signature_ok, eol_date, notes)
VALUES (@lang, @version, '', @sha256, false, sqlc.narg(eol_date), @notes)
ON CONFLICT (lang, version) DO NOTHING;

-- name: RuntimeUseByGroup :many
-- Igloos with each version installed, per group of their owners, for the
-- owners a role reaches: everyone (@everywhere), some cost centres or some
-- groups (spec §12.22 report). An igloo counts in every group its owner is in.
SELECT g.id AS group_id, g.name AS group_name, ir.lang, ir.version, count(DISTINCT ir.igloo_id) AS igloos
FROM igloo_runtimes ir
JOIN igloos i ON i.id = ir.igloo_id
JOIN users u ON u.id = i.owner_id
CROSS JOIN LATERAL member_groups_of(u.id) AS mg(group_id)
JOIN groups g ON g.id = mg.group_id
WHERE @everywhere::bool OR u.cost_centre = ANY(@cost_centres::text[])
   OR EXISTS (SELECT 1 FROM member_groups_of(u.id) AS m WHERE m = ANY(@groups::uuid[]))
GROUP BY g.id, g.name, ir.lang, ir.version
ORDER BY g.name, g.id, ir.lang, ir.version;

-- name: RuntimeIgloosAtRisk :many
-- Igloos with a deprecated or blocked version installed, blocked first, for
-- the owners a role reaches (as RuntimeUseByGroup).
SELECT i.id AS igloo_id, i.name AS igloo_name, u.id AS owner_id, u.display_name AS owner_name,
       ir.lang, ir.version, r.status, r.eol_date, r.blocked_at
FROM igloo_runtimes ir
JOIN runtimes r ON r.lang = ir.lang AND r.version = ir.version
JOIN igloos i ON i.id = ir.igloo_id
JOIN users u ON u.id = i.owner_id
WHERE r.status IN ('deprecated', 'blocked')
  AND (@everywhere::bool OR u.cost_centre = ANY(@cost_centres::text[])
       OR EXISTS (SELECT 1 FROM member_groups_of(u.id) AS m WHERE m = ANY(@groups::uuid[])))
ORDER BY r.status = 'blocked' DESC, ir.lang, ir.version, u.display_name, i.name;

-- name: ServableRuntime :one
-- The stored artifact with this SHA-256 that igloos may install: published
-- and not blocked (spec §12.22).
SELECT (CASE WHEN windows_sha256 = @sha256 THEN windows_sha256 ELSE artifact_ref END)::text AS artifact_ref FROM runtimes
WHERE status <> 'blocked' AND (sha256 = @sha256 AND published_at IS NOT NULL OR windows_sha256 = @sha256 AND windows_published_at IS NOT NULL)
LIMIT 1;

-- name: InstallableRuntimes :many
-- The versions that Linux igloos, or Windows igloos, may be given: published
-- and not blocked (spec §12.22).
SELECT lang, version, status, (CASE WHEN @windows::bool THEN windows_sha256 ELSE sha256 END)::text AS sha256, eol_date FROM runtimes
WHERE (CASE WHEN @windows::bool THEN windows_published_at ELSE published_at END) IS NOT NULL AND status <> 'blocked'
ORDER BY lang, version;

-- name: RecordIglooRuntime :exec
-- Records a version installed in an igloo, and why it has it.
INSERT INTO igloo_runtimes (igloo_id, lang, version, source) VALUES (@igloo_id, @lang, @version, @source)
ON CONFLICT (igloo_id, lang, version) DO UPDATE SET source = EXCLUDED.source, installed_at = now();

-- name: IglooRuntimeArtifacts :many
-- The versions installed in an igloo, with their artifacts, to apply again
-- alongside a new one.
SELECT ir.lang, ir.version, (CASE WHEN i.workspace_kind = 'vm_windows' THEN r.windows_sha256 ELSE r.sha256 END)::text AS sha256 FROM igloo_runtimes ir
JOIN igloos i ON i.id = ir.igloo_id
JOIN runtimes r ON r.lang = ir.lang AND r.version = ir.version
WHERE ir.igloo_id = @igloo_id ORDER BY ir.lang, ir.version;

-- name: IglooBlockedRuntimes :many
-- The blocked versions installed in an igloo, with when each was blocked
-- and why the igloo has it (spec §12.22, runtimes.block_grace_days).
SELECT ir.lang, ir.version, ir.source, r.blocked_at::timestamptz AS blocked_at FROM igloo_runtimes ir
JOIN runtimes r ON r.lang = ir.lang AND r.version = ir.version
WHERE ir.igloo_id = @igloo_id AND r.status = 'blocked' AND r.blocked_at IS NOT NULL
ORDER BY ir.lang, ir.version;

-- name: IgloosOnBlockedRuntimes :many
-- Igloos with a blocked version installed, for the owners' warnings.
SELECT i.id, i.owner_id, i.name, ir.lang, ir.version, r.blocked_at::timestamptz AS blocked_at FROM igloo_runtimes ir
JOIN runtimes r ON r.lang = ir.lang AND r.version = ir.version
JOIN igloos i ON i.id = ir.igloo_id
WHERE r.status = 'blocked' AND r.blocked_at IS NOT NULL AND i.status NOT IN ('deleting', 'archived')
ORDER BY i.id, ir.lang, ir.version;

-- name: ForgetIglooRuntime :exec
-- A version taken out of an igloo.
DELETE FROM igloo_runtimes WHERE igloo_id = @igloo_id AND lang = @lang AND version = @version;

-- name: IglooRuntimeVersions :many
-- The versions installed in an igloo, with their catalogue status.
SELECT ir.lang, ir.version, ir.source, r.status, r.eol_date FROM igloo_runtimes ir
JOIN runtimes r ON r.lang = ir.lang AND r.version = ir.version
WHERE ir.igloo_id = @igloo_id ORDER BY ir.lang, ir.version;

-- name: StartRuntimeRollout :exec
-- Starts the staged rollout of a newly published patch, again when its build
-- for the other kind of igloo comes later, and ends the rollouts of older
-- patches of the same release line (spec §12.22).
WITH ended AS (
    UPDATE runtime_rollouts e SET completed_at = now()
    WHERE e.lang = @lang::text AND e.version = ANY(@older::text[]) AND e.completed_at IS NULL
)
INSERT INTO runtime_rollouts (lang, version) VALUES (@lang::text, @version::text)
ON CONFLICT (lang, version) DO UPDATE SET stage = DEFAULT, stage_at = now(), completed_at = NULL;

-- name: RuntimeRollouts :many
-- Every rollout with how many igloos it updated and how many failed, newest first.
SELECT ro.lang, ro.version, ro.stage, ro.started_at, ro.stage_at, ro.paused_reason, ro.completed_at,
       count(ri.igloo_id) FILTER (WHERE ri.ok)::int AS updated,
       count(ri.igloo_id) FILTER (WHERE NOT ri.ok)::int AS failed
FROM runtime_rollouts ro
LEFT JOIN runtime_rollout_igloos ri ON ri.lang = ro.lang AND ri.version = ro.version
GROUP BY ro.lang, ro.version
ORDER BY ro.started_at DESC, ro.lang, ro.version;

-- name: RolloutReached :many
-- The igloos an active rollout has already tried.
SELECT ri.lang, ri.version, ri.igloo_id FROM runtime_rollout_igloos ri
WHERE EXISTS (SELECT 1 FROM runtime_rollouts ro WHERE ro.lang = ri.lang AND ro.version = ri.version AND ro.completed_at IS NULL);

-- name: RecordRolloutIgloo :exec
INSERT INTO runtime_rollout_igloos (lang, version, igloo_id, from_version, ok, error)
VALUES (@lang, @version, @igloo_id, @from_version, @ok, @error)
ON CONFLICT (lang, version, igloo_id) DO UPDATE SET from_version = EXCLUDED.from_version, ok = EXCLUDED.ok, error = EXCLUDED.error, at = now();

-- name: SetRolloutStage :exec
UPDATE runtime_rollouts SET stage = @stage, stage_at = now() WHERE lang = @lang AND version = @version;

-- name: PauseRollout :execrows
UPDATE runtime_rollouts SET paused_reason = @reason
WHERE lang = @lang AND version = @version AND completed_at IS NULL AND paused_reason = '';

-- name: ResumeRollout :execrows
-- Resumes a paused rollout. Its failed igloos are tried again and the
-- stage's soak starts over.
WITH retried AS (
    DELETE FROM runtime_rollout_igloos d WHERE d.lang = @lang::text AND d.version = @version::text AND NOT d.ok
)
UPDATE runtime_rollouts ro SET paused_reason = '', stage_at = now()
WHERE ro.lang = @lang::text AND ro.version = @version::text AND ro.completed_at IS NULL AND ro.paused_reason <> '';

-- name: ReplacedPatches :many
-- The patches a rollout replaced in an igloo that are still installed and
-- no longer its default, to take out at its Finish (spec §12.22).
SELECT DISTINCT ri.lang, ri.from_version FROM runtime_rollout_igloos ri
JOIN igloo_runtimes ir ON ir.igloo_id = ri.igloo_id AND ir.lang = ri.lang AND ir.version = ri.from_version
WHERE ri.igloo_id = @igloo_id AND ri.ok AND ir.source <> 'repo'
ORDER BY ri.lang, ri.from_version;

-- name: StampRuntime :exec
-- Names the change request behind a version published in this transaction.
UPDATE runtimes SET change_request_id = @change_request_id
WHERE lang = @lang AND version = @version AND (published_at = now() OR windows_published_at = now());
