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
