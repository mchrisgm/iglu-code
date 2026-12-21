-- name: WaitIgloo :one
-- Puts an igloo in the admission queue (spec §5.8, §12.9). A create waits as
-- a 'waiting' igloo; a start or resume keeps its status. Asking again while
-- it waits keeps its place.
UPDATE igloos SET
    status = CASE WHEN @wait_action::text = 'create' THEN 'waiting' ELSE status END,
    wait_action = @wait_action::text, wait_save_point = sqlc.narg(wait_save_point), wait_group_id = sqlc.narg(wait_group_id),
    wait_reason = @wait_reason, wait_since = now(), wait_until = now() + make_interval(mins => @timeout_minutes::int)
WHERE id = @id AND wait_action IS NULL
RETURNING *;

-- name: ClearIglooWait :exec
UPDATE igloos SET wait_action = NULL, wait_save_point = NULL, wait_group_id = NULL, wait_reason = '', wait_since = NULL, wait_until = NULL
WHERE id = @id AND status <> 'waiting';

-- name: IglooWaits :many
-- The admission queue, oldest first.
SELECT id, wait_action, wait_save_point, wait_group_id, wait_until FROM igloos WHERE wait_action IS NOT NULL ORDER BY wait_since, id;

-- name: LockWaitingCreate :one
SELECT * FROM igloos WHERE id = @id AND status = 'waiting' FOR UPDATE;

-- name: AdmitWaitingCreate :exec
-- A waiting create is admitted: it joins the provision queue.
UPDATE igloos SET status = 'queued', status_at = now(), wait_action = NULL, wait_save_point = NULL, wait_group_id = NULL,
    wait_reason = '', wait_since = NULL, wait_until = NULL
WHERE id = @id AND status = 'waiting';

-- name: EndIglooWait :one
-- A wait that timed out or was cancelled: a waiting create fails, a start or
-- resume stays where it was. @error says why, or is empty for a cancel.
UPDATE igloos SET status = CASE WHEN status = 'waiting' THEN 'error' ELSE status END,
    status_at = CASE WHEN status = 'waiting' THEN now() ELSE status_at END,
    error = CASE WHEN @error::text = '' THEN error ELSE @error::text END,
    wait_action = NULL, wait_save_point = NULL, wait_group_id = NULL, wait_reason = '', wait_since = NULL, wait_until = NULL
WHERE id = @id AND wait_action IS NOT NULL
RETURNING *;

-- name: DeleteWaitingCreate :one
-- A cancelled create: nothing was made for it, so its record goes.
DELETE FROM igloos WHERE id = @id AND status = 'waiting' RETURNING *;

-- name: UpdateIglooWait :one
-- A request still waiting, for a new reason: it keeps its place and timeout.
UPDATE igloos SET wait_group_id = sqlc.narg(wait_group_id), wait_reason = @wait_reason
WHERE id = @id AND wait_action IS NOT NULL
RETURNING *;

-- name: CountHostWaitsAhead :one
-- Requests waiting for the cluster's capacity (no group) that came before
-- @id, or all of them when @id is not waiting: a new request queues behind
-- them, so the queue stays first in, first out (spec §12.9).
SELECT count(*)::int FROM igloos i
WHERE i.wait_action IS NOT NULL AND i.wait_group_id IS NULL AND i.id IS DISTINCT FROM sqlc.arg(id)::uuid
  AND i.wait_since < coalesce((SELECT w.wait_since FROM igloos w WHERE w.id = sqlc.arg(id)::uuid AND w.wait_action IS NOT NULL), 'infinity');
