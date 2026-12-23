-- +goose Up
-- Who sees an alert (spec §4.1, §5.9, §17.4), in one place for the Alerts
-- page and the live console: a role's reach covers its person or team, no
-- information barrier hides that person unless a crossing opens the igloo,
-- and nobody sees an alert about themselves. An alert about nobody known, or
-- no team, is for a role without limits.
-- +goose StatementBegin
CREATE FUNCTION alert_shown(person uuid, igloo uuid, subject jsonb, viewer uuid, everywhere boolean, centres text[], scope uuid[], barred uuid[], opened uuid[]) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT person IS DISTINCT FROM viewer
       AND (person IS NULL OR person <> ALL(barred) OR coalesce(igloo = ANY(opened), false))
       AND (everywhere OR coalesce((subject ->> 'group_id')::uuid = ANY(scope), false)
            OR EXISTS (SELECT 1 FROM users u WHERE u.id = person
                AND (u.cost_centre = ANY(centres) OR EXISTS (SELECT 1 FROM member_groups_of(u.id) AS g WHERE g = ANY(scope)))))
$$;
-- +goose StatementEnd

-- Admins find alerts by rule and igloo (spec §29.2). The row names no
-- person, so an erasure leaves nothing here.
-- +goose StatementBegin
CREATE FUNCTION search_alert() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN PERFORM search_drop('alert', OLD.id::text); RETURN NULL; END IF;
    PERFORM search_put('alert', NEW.id::text, NEW.user_id, CASE WHEN NEW.subject_json ? 'group_id' THEN ARRAY[(NEW.subject_json ->> 'group_id')::uuid] END, NULL, NEW.rule_name,
        concat_ws(' · ', initcap(NEW.severity) || ' alert', CASE NEW.status WHEN 'false_positive' THEN 'false positive' ELSE NEW.status END, nullif(NEW.subject_json ->> 'igloo_name', '')),
        NEW.rule_id);
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER search_index AFTER INSERT OR DELETE ON alerts FOR EACH ROW EXECUTE FUNCTION search_alert();
CREATE TRIGGER search_index_update AFTER UPDATE OF status, user_id ON alerts FOR EACH ROW EXECUTE FUNCTION search_alert();

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION search_admin(s search_index, reach jsonb) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT coalesce((reach -> s.object_type ->> 'all')::boolean, false)
        OR s.scope_group_ids && ARRAY(SELECT jsonb_array_elements_text(coalesce(reach -> s.object_type -> 'groups', '[]')))::uuid[]
        OR (s.cost_centre <> '' AND coalesce(reach -> s.object_type -> 'centres' ? s.cost_centre, false))
        -- A site or an alert is reached by its person's groups and cost centre, read now.
        OR CASE WHEN s.object_type IN ('site', 'alert') THEN
            EXISTS (SELECT 1 FROM group_members m WHERE m.user_id = s.owner_id
                AND m.group_id = ANY(ARRAY(SELECT jsonb_array_elements_text(coalesce(reach -> s.object_type -> 'groups', '[]')))::uuid[]))
            OR EXISTS (SELECT 1 FROM users u WHERE u.id = s.owner_id AND u.cost_centre <> ''
                AND coalesce(reach -> s.object_type -> 'centres' ? u.cost_centre, false))
        ELSE false END
$$;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER search_index ON alerts;
DROP TRIGGER search_index_update ON alerts;
DROP FUNCTION search_alert();
DELETE FROM search_index WHERE object_type = 'alert';
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION search_admin(s search_index, reach jsonb) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT coalesce((reach -> s.object_type ->> 'all')::boolean, false)
        OR s.scope_group_ids && ARRAY(SELECT jsonb_array_elements_text(coalesce(reach -> s.object_type -> 'groups', '[]')))::uuid[]
        OR (s.cost_centre <> '' AND coalesce(reach -> s.object_type -> 'centres' ? s.cost_centre, false))
        OR CASE WHEN s.object_type = 'site' THEN
            EXISTS (SELECT 1 FROM group_members m WHERE m.user_id = s.owner_id
                AND m.group_id = ANY(ARRAY(SELECT jsonb_array_elements_text(coalesce(reach -> 'site' -> 'groups', '[]')))::uuid[]))
            OR EXISTS (SELECT 1 FROM users u WHERE u.id = s.owner_id AND u.cost_centre <> ''
                AND coalesce(reach -> 'site' -> 'centres' ? u.cost_centre, false))
        ELSE false END
$$;
-- +goose StatementEnd
DROP FUNCTION alert_shown(uuid, uuid, jsonb, uuid, boolean, text[], uuid[], uuid[], uuid[]);
