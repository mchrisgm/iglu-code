-- name: WantLive :one
-- A console is open on a server that does not lead (spec §15.3): asks the
-- leader for samples and reads the newest; failure is waiting until there is
-- a recent one. Whoever asks first in a while wakes the leader.
WITH before AS (SELECT max(wanted_at) AS at FROM live_relay),
told AS (SELECT pg_notify('iglu_changes', 'worker:live-relay') FROM before WHERE at IS NULL OR at < now() - interval '15 seconds')
INSERT INTO live_relay (id, wanted_at) SELECT 1, now() FROM (SELECT count(*) FROM told) AS t
ON CONFLICT (id) DO UPDATE SET wanted_at = now()
RETURNING (CASE WHEN sampled_at > now() - interval '12 seconds' THEN snapshot END)::bytea AS snapshot,
    (CASE WHEN sampled_at > now() - interval '12 seconds' THEN failure ELSE 'waiting' END)::text AS failure;

-- name: LiveWanted :one
-- Whether a console is open on another server.
SELECT EXISTS (SELECT 1 FROM live_relay WHERE wanted_at > now() - interval '15 seconds');

-- name: RelayLive :exec
-- The leader's newest sample, or why it has none.
WITH told AS (SELECT pg_notify('iglu_changes', 'live_relay'))
UPDATE live_relay SET sampled_at = now(), snapshot = @snapshot, failure = @failure FROM (SELECT count(*) FROM told) AS t;

-- name: AddConsoleLines :exec
-- Lines of this server's log, for every server's consoles (spec §15.3). One
-- server adds at a time, so a reader that has seen a line has been offered
-- all with lower numbers.
WITH one AS MATERIALIZED (SELECT pg_advisory_xact_lock(hashtextextended('console_lines', 0)))
INSERT INTO console_lines (source, line)
SELECT @source::text, l.line FROM (SELECT count(*) FROM one) AS o, unnest(@lines::text[]) WITH ORDINALITY AS l (line, nth) ORDER BY l.nth;

-- name: LastConsoleLine :one
SELECT coalesce(max(id), 0)::bigint FROM console_lines WHERE source = @source;

-- name: ConsoleLinesAfter :many
-- The newest lines after a number, newest first.
SELECT id, line FROM console_lines WHERE source = @source AND id > @after ORDER BY id DESC LIMIT @max_rows;

-- name: ConsoleLinesBefore :many
SELECT id, line FROM console_lines WHERE source = @source AND id < @before ORDER BY id DESC LIMIT @max_rows;

-- name: TrimConsoleLines :exec
-- Keeps a source's newest lines.
DELETE FROM console_lines AS c WHERE c.source = @source
  AND c.id <= (SELECT o.id FROM console_lines AS o WHERE o.source = @source ORDER BY o.id DESC OFFSET @keep::int LIMIT 1);
