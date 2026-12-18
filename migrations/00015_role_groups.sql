-- +goose Up
-- The Iglu groups a person counts in when roles are given to groups (spec
-- §4.1): the groups they were added to by hand and whose membership has not
-- ended, the groups linked to an Entra group their active Microsoft account
-- holds, and every group above those. Membership through a GitHub team is
-- left out on purpose: it never gives admin permissions.
CREATE FUNCTION role_groups_of(person uuid) RETURNS SETOF uuid
LANGUAGE sql STABLE AS $$
    WITH RECURSIVE held(group_id) AS (
        SELECT m.group_id FROM group_members m
        WHERE m.user_id = person AND (m.expires_at IS NULL OR m.expires_at > now())
        UNION
        SELECT l.group_id
        FROM group_external_links l
        JOIN external_groups e ON e.provider = l.provider AND e.group_id = l.group_ref
        JOIN identities i ON i.provider = e.provider AND i.subject = e.subject AND i.status = 'active'
        WHERE i.user_id = person AND l.provider = 'microsoft'
        UNION
        SELECT p.parent_group_id FROM held JOIN group_parents p ON p.group_id = held.group_id
    )
    SELECT group_id FROM held
$$;

-- +goose Down
DROP FUNCTION role_groups_of(uuid);
