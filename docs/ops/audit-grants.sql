-- Run once as the database owner after Iglu's first start (spec §21).
-- Iglu's own login role (here `iglu_app`; use yours) may add audit events and
-- read them, but never change or delete one. Migrations run as the owner.
--
--   psql "$OWNER_DATABASE_URL" -v app=iglu_app -f docs/ops/audit-grants.sql

REVOKE ALL ON audit_events FROM :"app";
GRANT SELECT, INSERT ON audit_events TO :"app";
-- The identity column needs no sequence grant: GENERATED ALWAYS uses the
-- table's own sequence under the INSERT privilege.

-- Retention (spec §21) deletes old events only through this owner-run function,
-- which refuses anything a recorded checkpoint does not cover.
GRANT EXECUTE ON FUNCTION audit_purge(bigint) TO :"app";
