-- name: BeatServer :exec
-- An Iglu server says that it runs (spec §15.3).
INSERT INTO server_instances (id, host, version, started_at, leads, report_json)
VALUES (@id, @host, @version, @started_at, @leads, @report_json)
ON CONFLICT (id) DO UPDATE SET seen_at = now(), leads = excluded.leads, report_json = excluded.report_json;

-- name: Servers :many
-- The servers seen in the last day, with the seconds since each was.
SELECT id, host, version, started_at, seen_at, leads, report_json, extract(epoch FROM now() - seen_at)::float8 AS silent_seconds
FROM server_instances ORDER BY started_at, id;

-- name: ForgetServer :exec
-- A server that stops takes its row along.
DELETE FROM server_instances WHERE id = @id;

-- name: ForgetLostServers :exec
-- One that never stopped properly is shown for a day.
DELETE FROM server_instances WHERE seen_at < now() - interval '1 day';

-- name: TakeToken :one
-- Spends one of a key's tokens, which refill evenly over a minute, if there
-- is one. left_then is what the first request of a burst leaves; with it,
-- excluded.tokens + 1 is the whole burst.
INSERT INTO rate_limits AS r (key, tokens, allowed) VALUES (@key, @left_then, true)
ON CONFLICT (key) DO UPDATE SET at = greatest(r.at, now()),
    allowed = least(excluded.tokens + 1, r.tokens + greatest(0, extract(epoch FROM now() - r.at)) * (excluded.tokens + 1) / 60) >= 1,
    tokens = least(excluded.tokens + 1, r.tokens + greatest(0, extract(epoch FROM now() - r.at)) * (excluded.tokens + 1) / 60)
        - (least(excluded.tokens + 1, r.tokens + greatest(0, extract(epoch FROM now() - r.at)) * (excluded.tokens + 1) / 60) >= 1)::int
RETURNING allowed, tokens;

-- name: ForgetTokens :exec
-- A minute without a request fills any key up again.
DELETE FROM rate_limits WHERE at < now() - interval '1 minute';
