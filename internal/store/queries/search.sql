-- name: SearchIndex :many
-- Objects matching a query that the caller may see (spec §29.2), filtered in
-- SQL before ranking, at most per_type a type, with each type's total. tsq is
-- a prefix tsquery the server builds from the query's words, prefix the
-- words in lower case with %. The rule of who sees what is the same in every
-- query here (see D-257): admin_all are the types the caller's admin reach
-- covers everywhere (never person, which barriers alone decide), admin_scoped
-- those it covers in part, as reach says.
SELECT object_type, object_id, title, subtitle, admin, total::bigint AS total,
    EXISTS (SELECT 1 FROM search_pins p WHERE p.user_id = @me AND p.object_type = hits.object_type AND p.object_id = hits.object_id) AS pinned
FROM (
    SELECT s.object_type, s.object_id, s.title, s.subtitle,
        ((s.object_type = ANY(@admin_all::text[]) OR (s.object_type = ANY(@admin_scoped::text[]) AND search_admin(s, @reach::jsonb)))
        AND NOT (s.object_type = 'site' AND coalesce(s.owner_id = @me, false)))::boolean AS admin,
        row_number() OVER (PARTITION BY s.object_type ORDER BY
            ts_rank(s.tsv, to_tsquery('simple', @tsq)) + CASE WHEN lower(s.title) LIKE @prefix THEN 1 ELSE 0 END DESC, s.title) AS n,
        count(*) OVER (PARTITION BY s.object_type) AS total
    FROM search_index s
    WHERE s.tsv @@ to_tsquery('simple', @tsq)
      AND (sqlc.narg(only_type)::text IS NULL OR s.object_type = sqlc.narg(only_type)::text)
      AND (s.object_type = 'help'
           OR (s.object_type = 'person' AND NOT (s.object_id = ANY(@barred::text[]))
               AND (NOT s.suspended OR search_admin(s, @reach::jsonb)))
           OR (s.object_type IN ('igloo', 'site', 'site_name', 'job', 'change_request') AND s.owner_id = @me)
           OR (s.object_type IN ('project', 'repo') AND (s.owner_id = @me OR EXISTS (SELECT 1 FROM project_members m
                   WHERE m.project_id = split_part(s.object_id, ' ', 1)::uuid AND m.user_id = @me)))
           OR (s.object_type = 'site_name' AND s.scope_group_ids && @my_groups::uuid[])
           OR (s.object_type = 'data_source' AND s.object_id = ANY(@data_ids::text[]))
           OR (s.object_type = 'site' AND s.object_id = ANY(@shared_ids::text[]))
           OR s.object_type = ANY(@admin_all::text[])
           OR (s.object_type = ANY(@admin_scoped::text[]) AND search_admin(s, @reach::jsonb)))
      -- Another person's site, or an alert about them, is not there across a
      -- barrier (spec §5.9), and nobody finds an alert about themselves.
      AND NOT (s.object_type IN ('site', 'alert') AND coalesce(s.owner_id::text = ANY(@barred::text[]), false))
      AND NOT (s.object_type = 'alert' AND coalesce(s.owner_id = @me, false))
) hits
WHERE n <= @per_type::int
ORDER BY object_type, n;

-- name: SearchIndexFuzzy :many
-- SearchIndex for close spellings of a title, for when the words found
-- nothing: trigram similarity to q, the query's words in lower case.
SELECT object_type, object_id, title, subtitle, admin, total::bigint AS total,
    EXISTS (SELECT 1 FROM search_pins p WHERE p.user_id = @me AND p.object_type = hits.object_type AND p.object_id = hits.object_id) AS pinned
FROM (
    SELECT s.object_type, s.object_id, s.title, s.subtitle,
        ((s.object_type = ANY(@admin_all::text[]) OR (s.object_type = ANY(@admin_scoped::text[]) AND search_admin(s, @reach::jsonb)))
        AND NOT (s.object_type = 'site' AND coalesce(s.owner_id = @me, false)))::boolean AS admin,
        row_number() OVER (PARTITION BY s.object_type ORDER BY similarity(lower(s.title), @q) DESC, s.title) AS n,
        count(*) OVER (PARTITION BY s.object_type) AS total
    FROM search_index s
    WHERE lower(s.title) % @q
      AND (sqlc.narg(only_type)::text IS NULL OR s.object_type = sqlc.narg(only_type)::text)
      AND (s.object_type = 'help'
           OR (s.object_type = 'person' AND NOT (s.object_id = ANY(@barred::text[]))
               AND (NOT s.suspended OR search_admin(s, @reach::jsonb)))
           OR (s.object_type IN ('igloo', 'site', 'site_name', 'job', 'change_request') AND s.owner_id = @me)
           OR (s.object_type IN ('project', 'repo') AND (s.owner_id = @me OR EXISTS (SELECT 1 FROM project_members m
                   WHERE m.project_id = split_part(s.object_id, ' ', 1)::uuid AND m.user_id = @me)))
           OR (s.object_type = 'site_name' AND s.scope_group_ids && @my_groups::uuid[])
           OR (s.object_type = 'data_source' AND s.object_id = ANY(@data_ids::text[]))
           OR (s.object_type = 'site' AND s.object_id = ANY(@shared_ids::text[]))
           OR s.object_type = ANY(@admin_all::text[])
           OR (s.object_type = ANY(@admin_scoped::text[]) AND search_admin(s, @reach::jsonb)))
      -- Another person's site, or an alert about them, is not there across a
      -- barrier (spec §5.9), and nobody finds an alert about themselves.
      AND NOT (s.object_type IN ('site', 'alert') AND coalesce(s.owner_id::text = ANY(@barred::text[]), false))
      AND NOT (s.object_type = 'alert' AND coalesce(s.owner_id = @me, false))
) hits
WHERE n <= @per_type::int
ORDER BY object_type, n;

-- name: SearchStarting :many
-- What the palette shows before anything is typed: the caller's pinned
-- objects, then what they chose lately, still only what they may see.
SELECT s.object_type, s.object_id, s.title, s.subtitle,
    ((s.object_type = ANY(@admin_all::text[]) OR (s.object_type = ANY(@admin_scoped::text[]) AND search_admin(s, @reach::jsonb)))
        AND NOT (s.object_type = 'site' AND coalesce(s.owner_id = @me, false)))::boolean AS admin,
    m.pinned::boolean AS pinned
FROM (
    SELECT object_type, object_id, bool_or(pinned) AS pinned, max(at) AS at FROM (
        SELECT p.object_type, p.object_id, true AS pinned, p.pinned_at AS at FROM search_pins p WHERE p.user_id = @me
        UNION ALL
        SELECT r.object_type, r.object_id, false, r.used_at FROM search_recent r WHERE r.user_id = @me
    ) both_kinds GROUP BY object_type, object_id
) m
JOIN search_index s ON s.object_type = m.object_type AND s.object_id = m.object_id
WHERE (s.object_type = 'help'
           OR (s.object_type = 'person' AND NOT (s.object_id = ANY(@barred::text[]))
               AND (NOT s.suspended OR search_admin(s, @reach::jsonb)))
           OR (s.object_type IN ('igloo', 'site', 'site_name', 'job', 'change_request') AND s.owner_id = @me)
           OR (s.object_type IN ('project', 'repo') AND (s.owner_id = @me OR EXISTS (SELECT 1 FROM project_members m
                   WHERE m.project_id = split_part(s.object_id, ' ', 1)::uuid AND m.user_id = @me)))
           OR (s.object_type = 'site_name' AND s.scope_group_ids && @my_groups::uuid[])
           OR (s.object_type = 'data_source' AND s.object_id = ANY(@data_ids::text[]))
           OR (s.object_type = 'site' AND s.object_id = ANY(@shared_ids::text[]))
           OR s.object_type = ANY(@admin_all::text[])
           OR (s.object_type = ANY(@admin_scoped::text[]) AND search_admin(s, @reach::jsonb)))
      -- Another person's site, or an alert about them, is not there across a
      -- barrier (spec §5.9), and nobody finds an alert about themselves.
      AND NOT (s.object_type IN ('site', 'alert') AND coalesce(s.owner_id::text = ANY(@barred::text[]), false))
      AND NOT (s.object_type = 'alert' AND coalesce(s.owner_id = @me, false))
ORDER BY m.pinned DESC, m.at DESC
LIMIT 12;

-- name: UseSearchResult :exec
INSERT INTO search_recent (user_id, object_type, object_id) VALUES (@user_id, @object_type, @object_id)
ON CONFLICT (user_id, object_type, object_id) DO UPDATE SET used_at = now();

-- name: TrimSearchRecent :exec
-- Keeps a person's 20 latest choices.
DELETE FROM search_recent r WHERE r.user_id = @me AND (r.object_type, r.object_id) NOT IN (
    SELECT x.object_type, x.object_id FROM search_recent x WHERE x.user_id = @me ORDER BY x.used_at DESC LIMIT 20);

-- name: PinSearchResult :exec
INSERT INTO search_pins (user_id, object_type, object_id) VALUES (@user_id, @object_type, @object_id)
ON CONFLICT DO NOTHING;

-- name: UnpinSearchResult :exec
DELETE FROM search_pins WHERE user_id = @user_id AND object_type = @object_type AND object_id = @object_id;

-- name: CountSearchPins :one
SELECT count(*) FROM search_pins WHERE user_id = @user_id;

-- name: SearchObjectExists :one
SELECT EXISTS (SELECT 1 FROM search_index WHERE object_type = @object_type AND object_id = @object_id);

-- name: PutStaticSearchObject :exec
-- Help sections and settings ship with the server, which writes them at start.
SELECT search_put(@object_type, @object_id, NULL, NULL, NULL, @title, @subtitle, @keywords);

-- name: DropStaleStaticSearchObjects :exec
DELETE FROM search_index WHERE object_type = ANY(@types::text[]) AND NOT (object_type || ':' || object_id = ANY(@keep::text[]));

-- name: SearchIglooStatuses :many
-- The status of a person's igloos among search results, for their actions.
SELECT id, status FROM igloos WHERE owner_id = @owner_id AND id = ANY(@ids::uuid[]);

-- name: SearchJobIgloos :many
-- The igloo of each job among search results, whose page the job opens.
SELECT id, igloo_id FROM jobs WHERE id = ANY(@ids::uuid[]);
