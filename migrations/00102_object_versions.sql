-- +goose Up
-- Versioning (spec §13.2): every applied change to a versioned object keeps
-- an immutable copy of the object as it was afterwards. json is NULL for the
-- version a delete made. version follows the object's own version number
-- where it has one, so "policy Dev-Standard v7" names the same thing in
-- both places (D-207).
CREATE TABLE object_versions (
    object_type       text        NOT NULL CHECK (length(object_type) BETWEEN 1 AND 40),
    object_id         text        NOT NULL CHECK (length(object_id) BETWEEN 1 AND 200),
    version           integer     NOT NULL CHECK (version > 0),
    json              jsonb,
    change_request_id uuid        REFERENCES change_requests (id) ON DELETE RESTRICT,
    applied_by        uuid        REFERENCES users (id) ON DELETE SET NULL,
    applied_at        timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (object_type, object_id, version)
);

-- +goose StatementBegin
CREATE FUNCTION object_versions_immutable() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'UPDATE' AND OLD.applied_by IS NOT NULL AND NEW.applied_by IS NULL
       AND (NEW.object_type, NEW.object_id, NEW.version, NEW.json, NEW.change_request_id, NEW.applied_at)
           IS NOT DISTINCT FROM (OLD.object_type, OLD.object_id, OLD.version, OLD.json, OLD.change_request_id, OLD.applied_at) THEN
        RETURN NEW; -- the user was deleted (ON DELETE SET NULL)
    END IF;
    RAISE EXCEPTION 'object versions are immutable';
END $$;
-- +goose StatementEnd

CREATE TRIGGER object_versions_immutable BEFORE UPDATE OR DELETE ON object_versions
    FOR EACH ROW EXECUTE FUNCTION object_versions_immutable();

-- +goose Down
DROP TABLE object_versions;
DROP FUNCTION object_versions_immutable();
