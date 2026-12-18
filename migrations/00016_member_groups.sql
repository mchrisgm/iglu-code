-- +goose Up
-- The Iglu groups a person is in directly, for the scope of a role (spec
-- §4.1): groups they were added to by hand whose membership has not ended,
-- and groups linked to an Entra group or GitHub team that an account of
-- theirs that is switched on holds. Unlike role_groups_of, GitHub counts:
-- a scope says whom a role may act on, and gives the person nothing.
CREATE FUNCTION member_groups_of(person uuid) RETURNS SETOF uuid
LANGUAGE sql STABLE AS $$
    SELECT m.group_id FROM group_members m
    WHERE m.user_id = person AND (m.expires_at IS NULL OR m.expires_at > now())
    UNION
    SELECT l.group_id
    FROM group_external_links l
    JOIN external_groups e ON e.provider = l.provider AND e.group_id = l.group_ref
    JOIN identities i ON i.provider = e.provider AND i.subject = e.subject AND i.status = 'active'
    WHERE i.user_id = person
$$;

-- +goose Down
DROP FUNCTION member_groups_of(uuid);
