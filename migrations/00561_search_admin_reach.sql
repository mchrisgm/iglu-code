-- +goose Up
-- Search (spec §29.2) also holds suspended people, redirected and cooling-off
-- site names, and lets a hosting admin's reach cover sites.
-- On the index itself, so a search never looks each person up.
ALTER TABLE search_index ADD COLUMN suspended boolean NOT NULL DEFAULT false;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION search_admin(s search_index, reach jsonb) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT coalesce((reach -> s.object_type ->> 'all')::boolean, false)
        OR s.scope_group_ids && ARRAY(SELECT jsonb_array_elements_text(coalesce(reach -> s.object_type -> 'groups', '[]')))::uuid[]
        OR (s.cost_centre <> '' AND coalesce(reach -> s.object_type -> 'centres' ? s.cost_centre, false))
        -- A site is reached by its owner's groups and cost centre, read now.
        OR CASE WHEN s.object_type = 'site' THEN
            EXISTS (SELECT 1 FROM group_members m WHERE m.user_id = s.owner_id
                AND m.group_id = ANY(ARRAY(SELECT jsonb_array_elements_text(coalesce(reach -> 'site' -> 'groups', '[]')))::uuid[]))
            OR EXISTS (SELECT 1 FROM users u WHERE u.id = s.owner_id AND u.cost_centre <> ''
                AND coalesce(reach -> 'site' -> 'centres' ? u.cost_centre, false))
        ELSE false END
$$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION search_user(u uuid) RETURNS void
LANGUAGE plpgsql AS $$
DECLARE r users%ROWTYPE;
BEGIN
    SELECT * INTO r FROM users WHERE id = u;
    IF NOT FOUND OR r.merged_into IS NOT NULL THEN
        PERFORM search_drop('person', u::text);
        RETURN;
    END IF;
    PERFORM search_put('person', u::text, NULL,
        ARRAY(SELECT group_id FROM group_members WHERE user_id = u), r.cost_centre, r.display_name,
        concat_ws(' · ', CASE WHEN r.status = 'suspended' THEN 'Suspended' END, nullif(r.job_title, ''), nullif(r.department, '')), r.email);
    UPDATE search_index SET suspended = r.status = 'suspended' WHERE object_type = 'person' AND object_id = u::text;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION search_site_name() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN PERFORM search_drop('site_name', OLD.name); RETURN NULL; END IF;
    PERFORM search_put('site_name', NEW.name, NEW.created_by,
        CASE WHEN NEW.owner_group IS NOT NULL THEN ARRAY[NEW.owner_group] END, NULL, NEW.name,
        CASE NEW.kind WHEN 'redirect' THEN 'Redirected name' WHEN 'cooldown' THEN 'Name in cooldown' ELSE 'Reserved name' END, NEW.reason);
    RETURN NULL;
END $$;
-- +goose StatementEnd
DROP TRIGGER search_index ON site_names;
CREATE TRIGGER search_index AFTER INSERT OR UPDATE OR DELETE ON site_names FOR EACH ROW EXECUTE FUNCTION search_site_name();
SELECT search_user(id) FROM users WHERE status <> 'active';
SELECT search_put('site_name', name, created_by, CASE WHEN owner_group IS NOT NULL THEN ARRAY[owner_group] END, NULL, name,
    CASE kind WHEN 'redirect' THEN 'Redirected name' ELSE 'Name in cooldown' END, reason) FROM site_names WHERE kind <> 'reserved';

-- +goose Down
DROP TRIGGER search_index ON site_names;
CREATE TRIGGER search_index AFTER INSERT OR UPDATE OR DELETE ON site_names FOR EACH ROW EXECUTE FUNCTION search_index_row();
DROP FUNCTION search_site_name();
DELETE FROM search_index WHERE object_type = 'site_name' AND subtitle <> 'Reserved name';
DELETE FROM search_index s USING users u WHERE s.object_type = 'person' AND s.object_id = u.id::text AND u.status <> 'active';
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION search_admin(s search_index, reach jsonb) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT coalesce((reach -> s.object_type ->> 'all')::boolean, false)
        OR s.scope_group_ids && ARRAY(SELECT jsonb_array_elements_text(coalesce(reach -> s.object_type -> 'groups', '[]')))::uuid[]
        OR (s.cost_centre <> '' AND coalesce(reach -> s.object_type -> 'centres' ? s.cost_centre, false))
$$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION search_user(u uuid) RETURNS void
LANGUAGE plpgsql AS $$
DECLARE r users%ROWTYPE;
BEGIN
    SELECT * INTO r FROM users WHERE id = u;
    IF NOT FOUND OR r.status <> 'active' OR r.merged_into IS NOT NULL THEN
        PERFORM search_drop('person', u::text);
        RETURN;
    END IF;
    PERFORM search_put('person', u::text, NULL,
        ARRAY(SELECT group_id FROM group_members WHERE user_id = u), r.cost_centre, r.display_name,
        concat_ws(' · ', nullif(r.job_title, ''), nullif(r.department, '')), r.email);
END $$;
-- +goose StatementEnd
ALTER TABLE search_index DROP COLUMN suspended;
