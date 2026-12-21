#!/bin/sh
# The read-only role Iglu connects as (spec §29.3). Its password comes from
# DEMO_READER_PASSWORD, never from this file.
set -eu
: "${DEMO_READER_PASSWORD:?set DEMO_MARKET_DATA_READER_PASSWORD}"
psql -v ON_ERROR_STOP=1 -v pw="$DEMO_READER_PASSWORD" --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" <<'SQL'
CREATE ROLE reader LOGIN PASSWORD :'pw';
ALTER ROLE reader SET default_transaction_read_only = on;
GRANT CONNECT ON DATABASE market TO reader;
GRANT USAGE ON SCHEMA public TO reader;
GRANT SELECT ON ALL TABLES IN SCHEMA public TO reader;
SQL
