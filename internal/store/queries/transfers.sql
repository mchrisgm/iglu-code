-- name: InsertTransferOffer :one
INSERT INTO transfer_offers (igloo_id, from_user_id, to_user_id, offered_by, message, created_at, expires_at)
VALUES (@igloo_id, @from_user_id, @to_user_id, @offered_by, @message, @now, @expires_at)
RETURNING *;

-- name: TransferOffer :one
SELECT sqlc.embed(o), i.name AS igloo_name, i.status AS igloo_status, i.status_detail AS igloo_detail, f.display_name AS from_name, t.display_name AS to_name, b.display_name AS by_name
FROM transfer_offers o JOIN igloos i ON i.id = o.igloo_id
    JOIN users f ON f.id = o.from_user_id JOIN users t ON t.id = o.to_user_id JOIN users b ON b.id = o.offered_by
WHERE o.id = @id;

-- name: OpenTransferOffers :many
-- The open offers a person has made, was made, or that are about an igloo of
-- theirs, newest first; or the one about an igloo.
SELECT sqlc.embed(o), i.name AS igloo_name, i.status AS igloo_status, i.status_detail AS igloo_detail, f.display_name AS from_name, t.display_name AS to_name, b.display_name AS by_name
FROM transfer_offers o JOIN igloos i ON i.id = o.igloo_id
    JOIN users f ON f.id = o.from_user_id JOIN users t ON t.id = o.to_user_id JOIN users b ON b.id = o.offered_by
WHERE o.status = 'open' AND o.expires_at > @now
  AND (o.igloo_id = sqlc.narg(igloo_id) OR sqlc.narg(user_id) IN (o.from_user_id, o.to_user_id, o.offered_by))
ORDER BY o.created_at DESC, o.id;

-- name: LockTransferOffer :one
-- The offer an igloo changes hands on: nobody withdraws or accepts it beside.
SELECT * FROM transfer_offers WHERE id = @id AND status = 'open' AND expires_at > @now FOR UPDATE;

-- name: CloseTransferOffer :one
UPDATE transfer_offers SET status = @status, decided_at = @now, problem = '' WHERE id = @id AND status = 'open' RETURNING *;

-- name: TransferOfferProblem :exec
UPDATE transfer_offers SET problem = @problem WHERE id = @id AND status = 'open';

-- name: ExpireTransferOffers :many
-- Offers past their time, to or by someone who is no longer active, or about
-- an igloo that is no longer the person's it was offered for. An igloo on its
-- way to its new owner is left to arrive.
-- The igloo is locked before the offer, as in KeepIgloo.
WITH due AS MATERIALIZED (
    SELECT o.id, i.name AS igloo_name, t.display_name AS to_name
    FROM transfer_offers o JOIN igloos i ON i.id = o.igloo_id JOIN users t ON t.id = o.to_user_id JOIN users b ON b.id = o.offered_by
    WHERE o.status = 'open' AND i.status <> 'saving'
      AND (o.expires_at <= @now OR t.status <> 'active' OR b.status <> 'active' OR i.owner_id <> o.from_user_id)
    ORDER BY i.id FOR KEY SHARE OF i
)
UPDATE transfer_offers o SET status = 'expired', decided_at = @now, problem = ''
FROM due WHERE o.id = due.id AND o.status = 'open'
RETURNING o.id, o.igloo_id, o.from_user_id, o.to_user_id, o.offered_by, due.igloo_name, due.to_name;

-- name: PurgeTransferOffers :execrows
-- The audit log keeps what became of an offer.
DELETE FROM transfer_offers WHERE status <> 'open' AND decided_at < @before;

-- name: IglooNamesOf :many
SELECT name FROM igloos WHERE owner_id = @owner_id;

-- name: TransferIgloo :one
-- Gives an igloo to someone else (spec §25.2), with the settings they may
-- have, unless its settings changed since those were worked out, or it was put
-- on hold or cut off from the network on its way. What was its
-- owner's alone goes: the project unless they are in it, a finish that waits
-- for jobs, its running programs, what they were told of its archive, so that the
-- new owner is warned as well, and what Iglu knows it delivered, so that the
-- next start delivers theirs. A pull request igloo becomes a normal one, which nothing cleans up.
UPDATE igloos i SET owner_id = @to_user_id, name = @name, settings_json = @settings_json, billing_group_id = sqlc.narg(billing_group_id),
    kind = 'normal', moved_from = NULL, finish_after_jobs = NULL, programs_point = NULL, delivered_secrets = '{}', data_files_hash = '',
    archive_notice = '', archive_notice_at = NULL,
    project_id = CASE WHEN EXISTS (SELECT 1 FROM projects p WHERE p.id = i.project_id AND (p.owner_id = @to_user_id
        OR EXISTS (SELECT 1 FROM project_members m WHERE m.project_id = p.id AND m.user_id = @to_user_id))) THEN i.project_id END
WHERE i.id = @id AND i.owner_id = @from_user_id AND i.settings_json = @was AND NOT i.legal_hold AND i.network_cut_at IS NULL
RETURNING *;

-- name: ForgetPersonalEvents :exec
-- An igloo's timeline goes to its new owner, without what it says of the
-- previous one: their editor settings and dotfiles, alerts about them, and what
-- setup steps printed.
WITH printed AS (UPDATE igloo_events e SET data_json = e.data_json - 'output' WHERE e.igloo_id = @igloo_id AND e.kind = 'setup.step_ended')
DELETE FROM igloo_events d WHERE d.igloo_id = @igloo_id
    AND (d.kind LIKE 'dotfiles.%' OR d.kind IN ('settings.imported', 'settings.extensions', 'settings.not_saved', 'settings.failed', 'alert.raised'));

-- name: DetachAllData :exec
DELETE FROM data_attachments WHERE igloo_id = @igloo_id;

-- name: DeleteIglooJobs :execrows
DELETE FROM jobs WHERE igloo_id = @igloo_id;

-- name: EndIglooSessions :exec
WITH t AS (DELETE FROM workspace_tickets k WHERE k.igloo_id = @igloo_id)
DELETE FROM workspace_sessions w WHERE w.igloo_id = @igloo_id;

-- name: EndIglooDownloads :exec
-- What someone asked to take out of an igloo that is no longer theirs.
UPDATE download_requests SET status = 'expired', decided_at = coalesce(decided_at, @now)
WHERE igloo_id = @igloo_id AND requester_id = @requester_id AND (status IN ('preparing', 'pending') OR status = 'approved' AND (staged OR uses_left > 0));

-- name: IglooPersonalTransferred :exec
-- The disk has the previous owner's editor settings. The new owner's replace
-- them, if they have any; else these stay in this igloo and are not taken for
-- theirs.
UPDATE igloo_personal p SET saved_hash = '', missing_extensions = '{}', dotfiles_due = false, tries = 0, problem = '',
    files_due = EXISTS (SELECT 1 FROM user_settings_sync s WHERE s.user_id = @user_id), extensions_due = EXISTS (SELECT 1 FROM user_settings_sync s WHERE s.user_id = @user_id)
WHERE p.igloo_id = @igloo_id;
