-- migr:statement 1
CREATE EXTENSION "pgcrypto";

-- migr:statement 2
DO $migr$ BEGIN IF (SELECT n.nspname FROM pg_extension e JOIN pg_namespace n ON n.oid = e.extnamespace WHERE e.extname = 'pgcrypto') IS DISTINCT FROM current_schema() THEN RAISE EXCEPTION 'extension % was installed into schema %, not the current schema %: its control file pins it to another schema, where migr does not track it; install it with raw SQL if you need it there', 'pgcrypto', (SELECT n.nspname FROM pg_extension e JOIN pg_namespace n ON n.oid = e.extnamespace WHERE e.extname = 'pgcrypto'), current_schema(); END IF; END $migr$;
