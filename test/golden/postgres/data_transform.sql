-- migr:statement 1
UPDATE "users" SET "email_key" = CAST(lower(CAST("email" AS text)) AS varchar(255));

-- migr:statement 2
DO 'DECLARE seq text; mx bigint; cur bigint; tbl text := ''users''; col text;
BEGIN
  FOREACH col IN ARRAY ARRAY[''email_key''] LOOP
    seq := pg_get_serial_sequence(quote_ident(tbl), col);
    IF seq IS NULL THEN CONTINUE; END IF;
    EXECUTE format(''SELECT max(%I) FROM %I'', col, tbl) INTO mx;
    IF mx IS NULL THEN CONTINUE; END IF;
    SELECT COALESCE(pg_sequence_last_value(seq::regclass), s.seqmin - 1) INTO cur
      FROM pg_sequence s WHERE s.seqrelid = seq::regclass;
    IF mx > cur THEN PERFORM setval(seq::regclass, mx); END IF;
  END LOOP;
END';
