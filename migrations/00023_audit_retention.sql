-- +goose Up
-- Retention for the audit log (spec §21). The app's database user has no
-- DELETE on audit_events (docs/ops/audit-grants.sql); it purges through this
-- function, which runs as the table's owner and deletes only what a recorded
-- checkpoint covers, and never anything newer than 30 days.
-- +goose StatementBegin
CREATE FUNCTION audit_purge(upto bigint) RETURNS bigint
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, public AS $$
DECLARE
    purged bigint;
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM audit_events
        WHERE action = 'audit.checkpoint' AND id > upto AND (details_json ->> 'last_id')::bigint = upto
    ) THEN
        RAISE EXCEPTION 'no checkpoint covers audit event %', upto;
    END IF;
    IF EXISTS (SELECT 1 FROM audit_events WHERE id <= upto AND ts > now() - interval '30 days') THEN
        RAISE EXCEPTION 'audit events newer than 30 days cannot be purged';
    END IF;
    DELETE FROM audit_events WHERE id <= upto;
    GET DIAGNOSTICS purged = ROW_COUNT;
    RETURN purged;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION audit_purge(bigint) FROM PUBLIC;

-- +goose Down
DROP FUNCTION audit_purge(bigint);
