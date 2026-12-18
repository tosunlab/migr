def up(s):
    s.raw(
        "postgres", "CREATE INDEX CONCURRENTLY idx_people_nickname ON people (nickname)"
    ).no_transaction().raw("postgres", "ANALYZE people").apply()


def down(s):
    s.raw("postgres", "DROP INDEX CONCURRENTLY idx_people_nickname").no_transaction().apply()
