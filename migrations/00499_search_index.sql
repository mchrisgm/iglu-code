-- +goose Up
-- Global search (spec §29.2, D-257): one row per searchable object, kept
-- current by triggers on the tables the objects live in, so no write path can
-- leave the index behind. Help sections and settings, which ship inside the
-- server, are written by the server at start.
CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE TABLE search_index (
    object_type     text        NOT NULL,
    object_id       text        NOT NULL,
    -- The person the object belongs to, for "my" objects.
    owner_id        uuid        REFERENCES users (id) ON DELETE CASCADE,
    -- The groups an admin's group scope must reach to see the object, and the
    -- cost centre a cost-centre scope must name (spec §4.1).
    scope_group_ids uuid[]      NOT NULL DEFAULT '{}',
    cost_centre     text        NOT NULL DEFAULT '',
    title           text        NOT NULL,
    subtitle        text        NOT NULL DEFAULT '',
    keywords        text        NOT NULL DEFAULT '',
    tsv             tsvector    GENERATED ALWAYS AS (
                        setweight(to_tsvector('simple'::regconfig, title), 'A') ||
                        setweight(to_tsvector('simple'::regconfig, subtitle), 'B') ||
                        setweight(to_tsvector('simple'::regconfig, keywords), 'C')) STORED,
    updated_at      timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (object_type, object_id)
);
CREATE INDEX search_index_tsv ON search_index USING gin (tsv);
CREATE INDEX search_index_title ON search_index USING gin (lower(title) gin_trgm_ops);
CREATE INDEX search_index_owner ON search_index (owner_id) WHERE owner_id IS NOT NULL;

-- What each person chose from search lately, and what they pinned.
CREATE TABLE search_recent (
    user_id     uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    object_type text        NOT NULL,
    object_id   text        NOT NULL,
    used_at     timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, object_type, object_id)
);
CREATE TABLE search_pins (
    user_id     uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    object_type text        NOT NULL,
    object_id   text        NOT NULL,
    pinned_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, object_type, object_id)
);

-- +goose StatementBegin
CREATE FUNCTION search_put(t text, id text, owner uuid, scope uuid[], centre text, ttl text, sub text, kw text) RETURNS void
LANGUAGE sql AS $$
    INSERT INTO search_index (object_type, object_id, owner_id, scope_group_ids, cost_centre, title, subtitle, keywords)
    VALUES (t, id, owner, coalesce(scope, '{}'), coalesce(centre, ''), ttl, coalesce(sub, ''), coalesce(kw, ''))
    ON CONFLICT (object_type, object_id) DO UPDATE SET owner_id = EXCLUDED.owner_id, scope_group_ids = EXCLUDED.scope_group_ids,
        cost_centre = EXCLUDED.cost_centre, title = EXCLUDED.title, subtitle = EXCLUDED.subtitle, keywords = EXCLUDED.keywords, updated_at = now()
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION search_drop(t text, id text) RETURNS void
LANGUAGE sql AS $$ DELETE FROM search_index WHERE object_type = t AND object_id = id $$;
-- +goose StatementEnd

-- Whether an admin's reach for the object's type covers it: everywhere, a
-- group the object is scoped to, or its cost centre. reach maps an object
-- type to {"all": bool, "groups": [uuid], "centres": [text]}, worked out from
-- the caller's permissions by the server.
-- +goose StatementBegin
CREATE FUNCTION search_admin(s search_index, reach jsonb) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT coalesce((reach -> s.object_type ->> 'all')::boolean, false)
        OR s.scope_group_ids && ARRAY(SELECT jsonb_array_elements_text(coalesce(reach -> s.object_type -> 'groups', '[]')))::uuid[]
        OR (s.cost_centre <> '' AND coalesce(reach -> s.object_type -> 'centres' ? s.cost_centre, false))
$$;
-- +goose StatementEnd

-- A person: active and not merged into another account. Their direct groups
-- and cost centre are what an admin's scope reaches them by.
-- +goose StatementBegin
CREATE FUNCTION search_user(u uuid) RETURNS void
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

-- +goose StatementBegin
CREATE FUNCTION search_policy(p uuid) RETURNS void
LANGUAGE plpgsql AS $$
DECLARE r policies%ROWTYPE;
BEGIN
    SELECT * INTO r FROM policies WHERE id = p;
    IF NOT FOUND THEN
        PERFORM search_drop('policy', p::text);
        RETURN;
    END IF;
    PERFORM search_put('policy', p::text, NULL, ARRAY(SELECT group_id FROM group_policies WHERE policy_id = p), '',
        r.name, r.description, r.kind);
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION search_index_row() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    CASE TG_TABLE_NAME
    WHEN 'igloos' THEN
        IF TG_OP = 'DELETE' THEN PERFORM search_drop('igloo', OLD.id::text); RETURN NULL; END IF;
        PERFORM search_put('igloo', NEW.id::text, NEW.owner_id, NULL, NULL, NEW.name, NEW.description,
            concat_ws(' ', NEW.template_id, NEW.short_id, CASE WHEN NEW.practice THEN 'practice' END));
    WHEN 'sites' THEN
        IF TG_OP = 'DELETE' OR NEW.ended_at IS NOT NULL THEN PERFORM search_drop('site', coalesce(NEW.id, OLD.id)::text); RETURN NULL; END IF;
        PERFORM search_put('site', NEW.id::text, NEW.owner_id, NULL, NULL, NEW.name, NEW.type || ' site', NEW.exposure);
    WHEN 'site_names' THEN
        IF TG_OP = 'DELETE' OR NEW.kind <> 'reserved' THEN PERFORM search_drop('site_name', coalesce(NEW.name, OLD.name)); RETURN NULL; END IF;
        PERFORM search_put('site_name', NEW.name, NEW.created_by,
            CASE WHEN NEW.owner_group IS NOT NULL THEN ARRAY[NEW.owner_group] END, NULL, NEW.name, 'Reserved name', NEW.reason);
    WHEN 'projects' THEN
        -- Its repos carry the project's owner and name, so they follow it.
        IF TG_OP = 'DELETE' OR NEW.archived_at IS NOT NULL THEN
            DELETE FROM search_index WHERE (object_type = 'project' AND object_id = coalesce(NEW.id, OLD.id)::text)
                OR (object_type = 'repo' AND split_part(object_id, ' ', 1) = coalesce(NEW.id, OLD.id)::text);
            RETURN NULL;
        END IF;
        PERFORM search_put('project', NEW.id::text, NEW.owner_id, NULL, NULL, NEW.name, NEW.description, NEW.slug);
        PERFORM search_put('repo', concat_ws(' ', r.project_id, r.provider, r.full_name), NEW.owner_id, NULL, NULL,
            r.full_name, 'Repository of ' || NEW.name, r.provider) FROM project_repos r WHERE r.project_id = NEW.id;
    WHEN 'project_repos' THEN
        -- A repo's id starts with its project's, which decides who sees it.
        IF TG_OP <> 'INSERT' THEN PERFORM search_drop('repo', concat_ws(' ', OLD.project_id, OLD.provider, OLD.full_name)); END IF;
        IF TG_OP <> 'DELETE' THEN
            PERFORM search_put('repo', concat_ws(' ', NEW.project_id, NEW.provider, NEW.full_name), p.owner_id, NULL, NULL,
                NEW.full_name, 'Repository of ' || p.name, NEW.provider) FROM projects p WHERE p.id = NEW.project_id AND p.archived_at IS NULL;
        END IF;
    WHEN 'data_sources' THEN
        IF TG_OP = 'DELETE' THEN PERFORM search_drop('data_source', OLD.slug); RETURN NULL; END IF;
        IF TG_OP = 'UPDATE' AND OLD.slug <> NEW.slug THEN PERFORM search_drop('data_source', OLD.slug); END IF;
        PERFORM search_put('data_source', NEW.slug, NULL, NULL, NULL, NEW.name, NEW.description,
            concat_ws(' ', NEW.slug, NEW.type, NEW.environment, NEW.classification, array_to_string(NEW.tags, ' ')));
    WHEN 'users' THEN
        PERFORM search_user(coalesce(NEW.id, OLD.id));
    WHEN 'group_members' THEN
        PERFORM search_user(coalesce(NEW.user_id, OLD.user_id));
        IF TG_OP = 'UPDATE' AND OLD.user_id <> NEW.user_id THEN PERFORM search_user(OLD.user_id); END IF;
    WHEN 'groups' THEN
        IF TG_OP = 'DELETE' THEN PERFORM search_drop('group', OLD.id::text); RETURN NULL; END IF;
        PERFORM search_put('group', NEW.id::text, NULL, ARRAY[NEW.id], NEW.cost_centre, NEW.name, NEW.description, NULL);
    WHEN 'policies' THEN
        PERFORM search_policy(coalesce(NEW.id, OLD.id));
    WHEN 'group_policies' THEN
        PERFORM search_policy(coalesce(NEW.policy_id, OLD.policy_id));
    WHEN 'roles' THEN
        IF TG_OP = 'DELETE' THEN PERFORM search_drop('role', OLD.id::text); RETURN NULL; END IF;
        PERFORM search_put('role', NEW.id::text, NULL, NULL, NULL, NEW.name, NEW.description, NULL);
    WHEN 'templates' THEN
        -- One row a template, whatever its versions.
        IF TG_OP = 'DELETE' AND NOT EXISTS (SELECT 1 FROM templates WHERE id = OLD.id) THEN
            PERFORM search_drop('template', OLD.id); RETURN NULL;
        END IF;
        IF TG_OP <> 'DELETE' THEN
            PERFORM search_put('template', NEW.id, NULL, NULL, NULL, NEW.name, NEW.description, concat_ws(' ', NEW.id, NEW.flavour));
        END IF;
    WHEN 'change_requests' THEN
        IF TG_OP = 'DELETE' THEN PERFORM search_drop('change_request', OLD.id::text); RETURN NULL; END IF;
        PERFORM search_put('change_request', NEW.id::text, NEW.author_id, NULL, NULL,
            initcap(replace(NEW.kind, '_', ' ')) || ' ' || NEW.operation, NEW.status, concat_ws(' ', NEW.target_id, NEW.reason));
    END CASE;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- Igloos, sites and people change often (status, activity, sign-ins): only a
-- change to what is indexed rewrites their row.
CREATE TRIGGER search_index AFTER INSERT OR DELETE ON igloos FOR EACH ROW EXECUTE FUNCTION search_index_row();
CREATE TRIGGER search_index_update AFTER UPDATE OF owner_id, name, description, template_id, short_id, practice ON igloos FOR EACH ROW EXECUTE FUNCTION search_index_row();
CREATE TRIGGER search_index AFTER INSERT OR DELETE ON sites FOR EACH ROW EXECUTE FUNCTION search_index_row();
CREATE TRIGGER search_index_update AFTER UPDATE OF owner_id, name, type, exposure, ended_at ON sites FOR EACH ROW EXECUTE FUNCTION search_index_row();
CREATE TRIGGER search_index AFTER INSERT OR UPDATE OR DELETE ON site_names FOR EACH ROW EXECUTE FUNCTION search_index_row();
CREATE TRIGGER search_index AFTER INSERT OR UPDATE OR DELETE ON projects FOR EACH ROW EXECUTE FUNCTION search_index_row();
CREATE TRIGGER search_index AFTER INSERT OR UPDATE OR DELETE ON project_repos FOR EACH ROW EXECUTE FUNCTION search_index_row();
CREATE TRIGGER search_index AFTER INSERT OR UPDATE OR DELETE ON data_sources FOR EACH ROW EXECUTE FUNCTION search_index_row();
CREATE TRIGGER search_index AFTER INSERT OR DELETE ON users FOR EACH ROW EXECUTE FUNCTION search_index_row();
CREATE TRIGGER search_index_update AFTER UPDATE OF display_name, email, status, merged_into, job_title, department, cost_centre ON users FOR EACH ROW EXECUTE FUNCTION search_index_row();
CREATE TRIGGER search_index AFTER INSERT OR UPDATE OR DELETE ON group_members FOR EACH ROW EXECUTE FUNCTION search_index_row();
CREATE TRIGGER search_index AFTER INSERT OR UPDATE OR DELETE ON groups FOR EACH ROW EXECUTE FUNCTION search_index_row();
CREATE TRIGGER search_index AFTER INSERT OR UPDATE OR DELETE ON policies FOR EACH ROW EXECUTE FUNCTION search_index_row();
CREATE TRIGGER search_index AFTER INSERT OR UPDATE OR DELETE ON group_policies FOR EACH ROW EXECUTE FUNCTION search_index_row();
CREATE TRIGGER search_index AFTER INSERT OR UPDATE OR DELETE ON roles FOR EACH ROW EXECUTE FUNCTION search_index_row();
CREATE TRIGGER search_index AFTER INSERT OR UPDATE OR DELETE ON templates FOR EACH ROW EXECUTE FUNCTION search_index_row();
CREATE TRIGGER search_index AFTER INSERT OR UPDATE OR DELETE ON change_requests FOR EACH ROW EXECUTE FUNCTION search_index_row();

-- What is already there.
SELECT search_put('igloo', id::text, owner_id, NULL, NULL, name, description,
    concat_ws(' ', template_id, short_id, CASE WHEN practice THEN 'practice' END)) FROM igloos;
SELECT search_put('site', id::text, owner_id, NULL, NULL, name, type || ' site', exposure) FROM sites WHERE ended_at IS NULL;
SELECT search_put('site_name', name, created_by, CASE WHEN owner_group IS NOT NULL THEN ARRAY[owner_group] END, NULL, name, 'Reserved name', reason)
    FROM site_names WHERE kind = 'reserved';
SELECT search_put('project', id::text, owner_id, NULL, NULL, name, description, slug) FROM projects WHERE archived_at IS NULL;
SELECT search_put('repo', concat_ws(' ', r.project_id, r.provider, r.full_name), p.owner_id, NULL, NULL, r.full_name, 'Repository of ' || p.name, r.provider)
    FROM project_repos r JOIN projects p ON p.id = r.project_id WHERE p.archived_at IS NULL;
SELECT search_put('data_source', slug, NULL, NULL, NULL, name, description,
    concat_ws(' ', slug, type, environment, classification, array_to_string(tags, ' '))) FROM data_sources;
SELECT search_user(id) FROM users;
SELECT search_put('group', id::text, NULL, ARRAY[id], cost_centre, name, description, NULL) FROM groups;
SELECT search_policy(id) FROM policies;
SELECT search_put('role', id::text, NULL, NULL, NULL, name, description, NULL) FROM roles;
SELECT DISTINCT ON (id) search_put('template', id, NULL, NULL, NULL, name, description, concat_ws(' ', id, flavour)) FROM templates ORDER BY id, built_at DESC NULLS LAST;
SELECT search_put('change_request', id::text, author_id, NULL, NULL, initcap(replace(kind, '_', ' ')) || ' ' || operation, status,
    concat_ws(' ', target_id, reason)) FROM change_requests;

-- +goose Down
DROP TRIGGER search_index ON projects;
DROP TRIGGER search_index ON project_repos;
DROP TRIGGER search_index ON igloos;
DROP TRIGGER search_index_update ON igloos;
DROP TRIGGER search_index ON sites;
DROP TRIGGER search_index_update ON sites;
DROP TRIGGER search_index_update ON users;
DROP TRIGGER search_index ON site_names;
DROP TRIGGER search_index ON data_sources;
DROP TRIGGER search_index ON users;
DROP TRIGGER search_index ON group_members;
DROP TRIGGER search_index ON groups;
DROP TRIGGER search_index ON policies;
DROP TRIGGER search_index ON group_policies;
DROP TRIGGER search_index ON roles;
DROP TRIGGER search_index ON templates;
DROP TRIGGER search_index ON change_requests;
DROP FUNCTION search_index_row();
DROP FUNCTION search_admin(search_index, jsonb);
DROP FUNCTION search_policy(uuid);
DROP FUNCTION search_user(uuid);
DROP FUNCTION search_drop(text, text);
DROP FUNCTION search_put(text, text, uuid, uuid[], text, text, text, text);
DROP TABLE search_pins;
DROP TABLE search_recent;
DROP TABLE search_index;
