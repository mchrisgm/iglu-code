-- name: InsertBuiltinPolicy :one
-- Writes a built-in policy from code the first time. Returns no row when it
-- is already there, or when a custom policy has the name (told apart by the
-- caller).
INSERT INTO policies (name, description, kind, fields, is_builtin)
VALUES ($1, $2, $3, $4, true)
ON CONFLICT (lower(name)) DO NOTHING
RETURNING id;

-- name: GetPolicyByName :one
SELECT id, is_builtin FROM policies WHERE lower(name) = lower(@name::text);

-- name: AttachPolicy :exec
INSERT INTO group_policies (group_id, policy_id) VALUES ($1, $2) ON CONFLICT DO NOTHING;

-- name: ListPolicies :many
SELECT p.id, p.name, p.description, p.kind, p.fields, p.is_builtin, p.version, p.updated_at,
       (SELECT count(*) FROM group_policies g WHERE g.policy_id = p.id)::int AS attached
FROM policies p;

-- name: CreatePolicy :one
INSERT INTO policies (name, description, kind, fields) VALUES ($1, $2, $3, $4) RETURNING id;

-- name: UpdatePolicy :execrows
-- Changes a custom policy if it is still at the version the caller read.
UPDATE policies SET name = $2, description = $3, kind = $4, fields = $5,
    version = version + 1, updated_at = now()
WHERE id = $1 AND version = @read_version AND NOT is_builtin;

-- name: DeletePolicy :execrows
DELETE FROM policies WHERE id = $1 AND NOT is_builtin
AND NOT EXISTS (SELECT 1 FROM group_policies WHERE policy_id = $1);

-- name: GetBuiltinGroupID :one
SELECT id FROM groups WHERE is_builtin AND name = $1;

-- name: DetachPolicy :execrows
DELETE FROM group_policies WHERE group_id = $1 AND policy_id = $2;

-- name: PolicyIDsOfGroup :many
SELECT policy_id FROM group_policies WHERE group_id = $1;

-- name: GroupExists :one
SELECT EXISTS (SELECT 1 FROM groups WHERE id = $1);

-- name: PolicySourcesOf :many
-- Every policy that reaches a person (spec §5.3 step 1): through the groups
-- they are in, every group above those, and Everyone, which counts as
-- farther than any nesting. A policy on several of those groups comes once,
-- from the nearest.
WITH RECURSIVE reach (group_id, depth) AS (
    SELECT g, 0 FROM member_groups_of(sqlc.arg(person)::uuid) AS g
    UNION
    SELECT p.parent_group_id, r.depth + 1
    FROM reach r JOIN group_parents p ON p.group_id = r.group_id
    WHERE r.depth < 10
), near AS (
    SELECT group_id, min(depth)::int AS depth FROM (
        SELECT group_id, depth FROM reach
        UNION ALL
        SELECT id, 6 FROM groups WHERE is_builtin AND name = 'Everyone'
    ) AS all_groups
    GROUP BY group_id
)
SELECT DISTINCT ON (p.id)
    p.id AS policy_id, p.name AS policy, p.kind, p.version, p.fields,
    g.id AS group_id, g.name AS group_name, near.depth
FROM near
JOIN group_policies gp ON gp.group_id = near.group_id
JOIN policies p ON p.id = gp.policy_id
JOIN groups g ON g.id = near.group_id
ORDER BY p.id, near.depth, g.name;

-- name: NextMembershipEnd :one
-- When the first of a person's memberships that has not ended yet ends; a
-- cached entitlement must not outlive it, since an ending fires no trigger.
SELECT min(expires_at)::timestamptz FROM group_members
WHERE user_id = $1 AND expires_at > now();

-- name: PolicySourcesOfGroups :many
-- The policies a member of these groups gets through them (spec §5.7, a
-- group's Effective settings; §4.2, an invited person's): the groups' own,
-- every group above them, and Everyone, each policy once from the nearest,
-- as in PolicySourcesOf.
WITH RECURSIVE reach (group_id, depth) AS (
    SELECT unnest(sqlc.arg(group_ids)::uuid[]), 0
    UNION
    SELECT p.parent_group_id, r.depth + 1
    FROM reach r JOIN group_parents p ON p.group_id = r.group_id
    WHERE r.depth < 10
), near AS (
    SELECT group_id, min(depth)::int AS depth FROM (
        SELECT group_id, depth FROM reach
        UNION ALL
        SELECT id, 6 FROM groups WHERE is_builtin AND name = 'Everyone'
    ) AS all_groups
    GROUP BY group_id
)
SELECT DISTINCT ON (p.id)
    p.id AS policy_id, p.name AS policy, p.kind, p.version, p.fields,
    g.id AS group_id, g.name AS group_name, near.depth
FROM near
JOIN group_policies gp ON gp.group_id = near.group_id
JOIN policies p ON p.id = gp.policy_id
JOIN groups g ON g.id = near.group_id
ORDER BY p.id, near.depth, g.name;

-- name: GroupName :one
SELECT name FROM groups WHERE id = $1;

-- name: SettingUsage :many
-- Each group that holds a value for a policy field through a policy attached
-- to the group itself (spec §5.7, Per-group values).
SELECT g.id AS group_id, g.name AS group_name, p.id AS policy_id, p.name AS policy,
       p.kind, p.version, (p.fields -> sqlc.arg(key)::text)::jsonb AS value
FROM group_policies gp
JOIN policies p ON p.id = gp.policy_id
JOIN groups g ON g.id = gp.group_id
WHERE p.fields -> sqlc.arg(key)::text IS NOT NULL
ORDER BY g.name, p.name;

-- name: UsersReachedBy :one
-- The active people a policy on this group reaches: members of the group and
-- of every group below it, by the same rule as PolicySourcesOf; everyone,
-- for Everyone.
-- shortcut: asks member_groups_of once per person, fine to a few thousand
-- people; walk the members of the groups below instead if that grows slow.
WITH RECURSIVE below (group_id) AS (
    SELECT sqlc.arg(group_id)::uuid
    UNION
    SELECT gp.group_id FROM group_parents gp JOIN below b ON gp.parent_group_id = b.group_id
)
SELECT count(*)::int FROM users u
WHERE u.status = 'active' AND (
    EXISTS (SELECT 1 FROM groups WHERE id = sqlc.arg(group_id)::uuid AND is_builtin AND name = 'Everyone')
    OR EXISTS (SELECT 1 FROM member_groups_of(u.id) m WHERE m IN (SELECT group_id FROM below))
);

-- name: PolicyRuntimeDefaults :many
-- The language versions any attached policy picks first (runtimes.defaults,
-- spec §12.22), to bake into templates.
SELECT DISTINCT d.key::text AS lang, d.value::text AS pattern
FROM policies p, jsonb_each_text(coalesce(p.fields -> 'runtimes.defaults', '{}')) AS d
WHERE EXISTS (SELECT 1 FROM group_policies g WHERE g.policy_id = p.id)
ORDER BY 1, 2;
