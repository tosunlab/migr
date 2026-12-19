-- migr:statement 1
INSERT INTO "users_archive" ("id", "email_address")
SELECT "id", "email" FROM "users";

-- migr:statement 2
DO 'DECLARE seq text; mx bigint; cur bigint; tbl text := ''users_archive''; col text;
BEGIN
  FOREACH col IN ARRAY ARRAY[''id'', ''email_address''] LOOP
    seq := pg_get_serial_sequence(quote_ident(tbl), col);
    IF seq IS NULL THEN CONTINUE; END IF;
    EXECUTE format(''SELECT max(%I) FROM %I'', col, tbl) INTO mx;
    IF mx IS NULL THEN CONTINUE; END IF;
    SELECT COALESCE(pg_sequence_last_value(seq::regclass), s.seqmin - 1) INTO cur
      FROM pg_sequence s WHERE s.seqrelid = seq::regclass;
    IF mx > cur THEN PERFORM setval(seq::regclass, mx); END IF;
  END LOOP;
END';
