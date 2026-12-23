-- name: WaitIgloo :one
-- Puts an igloo in the admission queue (spec §5.8, §12.9). A create waits as
-- a 'waiting' igloo; a start or resume keeps its status. Asking again while
-- it waits keeps its place.
UPDATE igloos SET
    status = CASE WHEN @wait_action::text = 'create' THEN 'waiting' ELSE status END,
    wait_action = @wait_action::text, wait_save_point = sqlc.narg(wait_save_point), wait_group_id = sqlc.narg(wait_group_id),
    wait_reason = @wait_reason, wait_since = now(), wait_until = now() + make_interval(mins => @timeout_minutes::int),
    wait_priority = @wait_priority, wait_gpu = @wait_gpu
WHERE id = @id AND wait_action IS NULL
RETURNING *;

-- name: ClearIglooWait :exec
UPDATE igloos SET wait_action = NULL, wait_save_point = NULL, wait_group_id = NULL, wait_reason = '', wait_since = NULL, wait_until = NULL, wait_priority = 0
WHERE id = @id AND status <> 'waiting';

-- name: IglooWaits :many
-- The admission queue: promoted requests, then priority groups', then the
-- rest, oldest first in each (spec §12.9).
SELECT id, wait_action, wait_save_point, wait_group_id, wait_until, wait_gpu FROM igloos WHERE wait_action IS NOT NULL
ORDER BY wait_priority DESC, wait_since, id;

-- name: LockWaitingCreate :one
SELECT * FROM igloos WHERE id = @id AND status = 'waiting' FOR UPDATE;

-- name: AdmitWaitingCreate :exec
-- A waiting create is admitted: it joins the provision queue.
UPDATE igloos SET status = 'queued', status_at = now(), wait_action = NULL, wait_save_point = NULL, wait_group_id = NULL,
    wait_reason = '', wait_since = NULL, wait_until = NULL, wait_priority = 0
WHERE id = @id AND status = 'waiting';

-- name: EndIglooWait :one
-- A wait that timed out or was cancelled: a waiting create fails, a start or
-- resume stays where it was. @error says why, or is empty for a cancel. An
-- igloo in the archive may be past its last day by then, so its owner is
-- warned afresh before it is deleted.
UPDATE igloos SET status = CASE WHEN status = 'waiting' THEN 'error' ELSE status END,
    status_at = CASE WHEN status = 'waiting' THEN now() ELSE status_at END,
    error = CASE WHEN @error::text = '' THEN error ELSE @error::text END,
    archive_notice = CASE WHEN archived_at IS NULL THEN archive_notice ELSE '' END,
    wait_action = NULL, wait_save_point = NULL, wait_group_id = NULL, wait_reason = '', wait_since = NULL, wait_until = NULL, wait_priority = 0
WHERE id = @id AND wait_action IS NOT NULL
RETURNING *;

-- name: DeleteWaitingCreate :one
-- A cancelled create: nothing was made for it, so its record goes.
DELETE FROM igloos WHERE id = @id AND status = 'waiting' RETURNING *;

-- name: UpdateIglooWait :one
-- A request still waiting, for a new reason: it keeps its place and timeout.
UPDATE igloos SET wait_group_id = sqlc.narg(wait_group_id), wait_reason = @wait_reason, wait_gpu = @wait_gpu
WHERE id = @id AND wait_action IS NOT NULL
RETURNING *;

-- name: CountHostWaitsAhead :one
-- Requests waiting for the cluster's capacity (no group) ahead of @id in
-- the queue's order, or, when @id is not waiting, those a new request of
-- @priority would queue behind (spec §12.9). @past_creates leaves new igloos
-- out: they wait for encrypted storage, and @id has its disk on another
-- (spec §18). One that waits for a GPU is ahead only of those that ask for
-- the same.
WITH me AS (SELECT w.wait_priority, w.wait_since, w.id FROM igloos w WHERE w.id = sqlc.arg(id)::uuid AND w.wait_action IS NOT NULL)
SELECT count(*)::int FROM igloos i LEFT JOIN me ON true
WHERE i.wait_action IS NOT NULL AND i.wait_group_id IS NULL AND i.id IS DISTINCT FROM sqlc.arg(id)::uuid
  AND i.wait_gpu IN ('', sqlc.arg(gpu)::text)
  AND CASE WHEN me.id IS NULL THEN i.wait_priority >= sqlc.arg(priority)::smallint
           ELSE (-i.wait_priority, i.wait_since, i.id) < (-me.wait_priority, me.wait_since, me.id) END
  AND NOT (sqlc.arg(past_creates)::boolean AND i.wait_action = 'create');

-- name: TeamWaitAhead :one
-- The group of the first request waiting for one of @groups' pooled quotas
-- ahead of @id, ordered as CountHostWaitsAhead does (spec §5.8). One that
-- waits for the team's GPUs is ahead only of those that ask for one.
WITH me AS (SELECT w.wait_priority, w.wait_since, w.id FROM igloos w WHERE w.id = sqlc.arg(id)::uuid AND w.wait_action IS NOT NULL)
SELECT i.wait_group_id FROM igloos i LEFT JOIN me ON true
WHERE i.wait_action IS NOT NULL AND i.wait_group_id = ANY(sqlc.arg(groups)::uuid[]) AND i.id IS DISTINCT FROM sqlc.arg(id)::uuid
  AND (i.wait_gpu = '' OR sqlc.arg(gpu)::text <> '')
  AND CASE WHEN me.id IS NULL THEN i.wait_priority >= sqlc.arg(priority)::smallint
           ELSE (-i.wait_priority, i.wait_since, i.id) < (-me.wait_priority, me.wait_since, me.id) END
ORDER BY i.wait_priority DESC, i.wait_since, i.id
LIMIT 1;

-- name: InNamedGroup :one
-- Whether a person is in one of the named groups, or a group below one
-- (capacity.priority_groups, spec §12.9; saving.legal_hold_groups, §12.8).
WITH RECURSIVE up(id) AS (
    SELECT g FROM member_groups_of(sqlc.arg(person)::uuid) AS g
    UNION
    SELECT p.parent_group_id FROM up JOIN group_parents p ON p.group_id = up.id
)
SELECT EXISTS (SELECT 1 FROM groups g JOIN up ON up.id = g.id WHERE lower(g.name) = ANY(sqlc.arg(names)::text[]));

-- name: PromoteIglooWait :one
-- An admin moves a waiting request to the front (spec §12.9).
UPDATE igloos SET wait_priority = 2 WHERE id = @id AND wait_action IS NOT NULL RETURNING *;
