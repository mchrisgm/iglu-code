-- name: NamingRules :many
SELECT * FROM naming_rules ORDER BY lower(name);

-- name: NamingRule :one
SELECT * FROM naming_rules WHERE id = @id;

-- name: InsertNamingRule :exec
INSERT INTO naming_rules (id, name, applies_to, template, allowed_pattern, min_len, max_len, "case", separator,
    reserved_words, uniqueness, user_editable, description)
VALUES (@id, @name, @applies_to, @template, @allowed_pattern, @min_len, @max_len, @letter_case, @separator,
    @reserved_words, @uniqueness, @user_editable, @description);

-- name: UpdateNamingRule :one
-- Changes a rule only at the version the caller read.
UPDATE naming_rules SET name = @name, applies_to = @applies_to, template = @template, allowed_pattern = @allowed_pattern,
    min_len = @min_len, max_len = @max_len, "case" = @letter_case, separator = @separator, reserved_words = @reserved_words,
    uniqueness = @uniqueness, user_editable = @user_editable, description = @description,
    version = version + 1, updated_at = now()
WHERE id = @id AND version = @version
RETURNING id;

-- name: DeleteNamingRule :execrows
-- Deletes a rule only while no policy names it.
DELETE FROM naming_rules r WHERE r.id = @id
  AND NOT EXISTS (SELECT 1 FROM policies p WHERE p.fields->'projects.naming_rules' @> to_jsonb(r.id)
      OR p.fields->'igloos.naming_rule' @> to_jsonb(r.id) OR p.fields->'hosting.naming_rule' @> to_jsonb(r.id)
      OR p.fields->'templates.naming_rule' @> to_jsonb(r.id));

-- name: IglooNameTaken :one
-- Whether the person already has an igloo by this name.
SELECT EXISTS (SELECT 1 FROM igloos WHERE owner_id = @owner_id AND name = @name);

-- name: SiteNameTaken :one
SELECT EXISTS (SELECT 1 FROM sites WHERE name = @name AND ended_at IS NULL);

-- name: NamingUser :one
-- What fills a naming rule's {user} and {costcentre} for a person.
SELECT u.display_name, coalesce(u.email, '')::text AS email, coalesce(u.cost_centre, '')::text AS cost_centre,
    coalesce((SELECT i.login FROM identities i WHERE i.user_id = u.id ORDER BY i.linked_at LIMIT 1), '')::text AS login
FROM users u WHERE u.id = @id;

-- name: NamingGroups :many
-- The groups a person is in now, by hand or through a provider link, built-in
-- ones last, for {group}.
SELECT g.id, g.name, g.cost_centre FROM groups g
WHERE g.id IN (
  SELECT m.group_id FROM group_members m
  WHERE m.user_id = @user_id AND (m.expires_at IS NULL OR m.expires_at > now())
  UNION
  SELECT l.group_id FROM group_external_links l
  JOIN external_groups e ON e.provider = l.provider AND e.group_id = l.group_ref
  JOIN identities i ON i.provider = e.provider AND i.subject = e.subject AND i.status = 'active'
  WHERE i.user_id = @user_id)
ORDER BY g.is_builtin, lower(g.name);
