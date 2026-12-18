-- migr:statement 1
CREATE EXTENSION "hstore" VERSION '1.4';

-- migr:statement 2
DO $migr$ BEGIN IF (SELECT n.nspname FROM pg_extension e JOIN pg_namespace n ON n.oid = e.extnamespace WHERE e.extname = 'hstore') IS DISTINCT FROM current_schema() THEN RAISE EXCEPTION 'extension % was installed into schema %, not the current schema %: its control file pins it to another schema, where migr does not track it; install it with raw SQL if you need it there', 'hstore', (SELECT n.nspname FROM pg_extension e JOIN pg_namespace n ON n.oid = e.extnamespace WHERE e.extname = 'hstore'), current_schema(); END IF; END $migr$;
