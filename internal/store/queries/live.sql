-- name: LiveIgloos :many
-- Every igloo with what the live console shows of it (spec §19.5), read on
-- each tick of the fast sampler while a console is open.
SELECT i.id, i.name, i.status, i.workspace_kind, i.template_id, i.template_version, i.node,
       coalesce(host(i.ip), '')::text AS ip, coalesce(i.vmid, 0)::int AS vmid,
       i.last_active_at, i.legal_hold, (i.quarantine_json <> '{}'::jsonb)::bool AS quarantined,
       i.owner_id, u.display_name AS owner_name,
       -- The owner's groups, primary first: direct memberships by when they
       -- began, then groups held through Entra or GitHub by name (D-311).
       -- Built-in groups such as Everyone tell an admin nothing and are left out.
       coalesce((SELECT array_agg(g.id ORDER BY m.added_at NULLS LAST, g.name, g.id)
                 FROM member_groups_of(i.owner_id) AS mg(id)
                 JOIN groups g ON g.id = mg.id AND NOT g.is_builtin
                 LEFT JOIN group_members m ON m.group_id = g.id AND m.user_id = i.owner_id),
                '{}')::uuid[] AS group_ids,
       coalesce((SELECT array_agg(g.name ORDER BY m.added_at NULLS LAST, g.name, g.id)
                 FROM member_groups_of(i.owner_id) AS mg(id)
                 JOIN groups g ON g.id = mg.id AND NOT g.is_builtin
                 LEFT JOIN group_members m ON m.group_id = g.id AND m.user_id = i.owner_id),
                '{}')::text[] AS group_names
FROM igloos i
JOIN users u ON u.id = i.owner_id
ORDER BY i.name, i.id;

-- name: OwnersInReach :many
-- The owners of igloos that a role limited to some cost centres or groups
-- reaches, by the same rule as ListUsers.
SELECT DISTINCT i.owner_id
FROM igloos i
JOIN users u ON u.id = i.owner_id
WHERE @everywhere::bool OR u.cost_centre = ANY(@cost_centres::text[])
   OR EXISTS (SELECT 1 FROM member_groups_of(u.id) AS g WHERE g = ANY(@groups::uuid[]));

-- name: LoginsSince :one
-- Successful sign-ins since a time, for the live console's header.
SELECT count(*)::int FROM audit_events
WHERE action IN ('auth.login', 'auth.break_glass') AND outcome = 'success' AND ts >= @since::timestamptz;
