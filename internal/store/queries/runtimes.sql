-- name: Runtimes :many
-- The runtime catalogue with the igloos that use each version (spec §12.22).
SELECT r.lang, r.version, r.status, r.artifact_ref, r.sha256, r.signature_ok, r.eol_date, r.notes,
       r.published_at, r.published_by, r.blocked_at, r.created_at, r.scan_json, r.scanned_at,
       (SELECT count(*) FROM igloo_runtimes ir WHERE ir.lang = r.lang AND ir.version = r.version) AS igloos
FROM runtimes r ORDER BY r.lang, r.created_at, r.version;

-- name: SetRuntimeStatus :one
-- Publishing (the first move to current or supported) records who and when;
-- the grace period of a blocked version counts from when it was first blocked.
UPDATE runtimes r SET status = @status,
    published_at = CASE WHEN r.published_at IS NULL AND @status IN ('current', 'supported') THEN now() ELSE r.published_at END,
    published_by = CASE WHEN r.published_at IS NULL AND @status IN ('current', 'supported') THEN sqlc.narg(by)::uuid ELSE r.published_by END,
    blocked_at = CASE WHEN @status = 'blocked' THEN coalesce(r.blocked_at, now()) END
FROM (SELECT status, published_at IS NOT NULL AS published FROM runtimes WHERE lang = @lang AND version = @version FOR UPDATE) was
WHERE r.lang = @lang AND r.version = @version
RETURNING was.status AS was, was.published::boolean AS was_published;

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
SELECT artifact_ref FROM runtimes
WHERE sha256 = @sha256 AND published_at IS NOT NULL AND status <> 'blocked'
LIMIT 1;

-- name: InstallableRuntimes :many
-- The versions igloos may be given: published and not blocked (spec §12.22).
SELECT lang, version, status, sha256, eol_date FROM runtimes
WHERE published_at IS NOT NULL AND status <> 'blocked'
ORDER BY lang, version;

-- name: RecordIglooRuntime :exec
-- Records a version installed in an igloo, and why it has it.
INSERT INTO igloo_runtimes (igloo_id, lang, version, source) VALUES (@igloo_id, @lang, @version, @source)
ON CONFLICT (igloo_id, lang, version) DO UPDATE SET source = EXCLUDED.source, installed_at = now();

-- name: IglooRuntimeArtifacts :many
-- The versions installed in an igloo, with their artifacts, to apply again
-- alongside a new one.
SELECT ir.lang, ir.version, r.sha256 FROM igloo_runtimes ir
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
