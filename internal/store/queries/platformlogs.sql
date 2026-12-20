-- name: InsertPlatformLogs :exec
-- A batch of lines from the ring (spec §19.5).
INSERT INTO platform_logs (ts, level, event, msg, line)
SELECT unnest(@ts::timestamptz[]), unnest(@levels::text[]), unnest(@events::text[]), unnest(@msgs::text[]), unnest(@lines::jsonb[]);

-- name: PlatformLogsBefore :many
-- Lines older than a time, newest first: at or above a level (the levels
-- given), with text found anywhere in the line, any case, and an event
-- starting with the prefix (escaped for LIKE).
SELECT id, ts, level, event, msg, line FROM platform_logs
WHERE ts < @before::timestamptz
  AND (cardinality(@levels::text[]) = 0 OR level = ANY(@levels::text[]))
  AND (sqlc.narg(text)::text IS NULL OR line::text ILIKE '%' || sqlc.narg(text)::text || '%' ESCAPE '\')
  AND event LIKE @event_prefix::text || '%' ESCAPE '\'
ORDER BY ts DESC, id DESC
LIMIT @max_rows;

-- name: DeletePlatformLogsBefore :execrows
DELETE FROM platform_logs WHERE ts < @before::timestamptz;
