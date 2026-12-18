from migr import Column, literal, t


def counted(rows):
    if len(rows.rows) != 1:
        return False
    row = rows.rows[0]
    if len(row) != 1:
        return False
    value = row[0]
    return value is not None and value != "0"


def up(s):
    tiers = s.query("SELECT count(*) FROM people WHERE tier IS NULL")
    notes = s.query("SELECT count(*) FROM people WHERE note IS NULL")

    s.exec("UPDATE people SET tier = 'free' WHERE tier IS NULL")

    s.raw("postgres", "ANALYZE people").apply()

    people = s.table("people").add_column("tier_backfilled", t.bool())

    if counted(tiers):
        people.default(literal("true"))

    if counted(notes):
        people.null()

    people.apply()


def down(s):
    s.table("people").drop_column("tier_backfilled").was(
        Column(name="tier_backfilled", type=t.bool(), default=literal("true"))
    ).apply()

    s.raw("postgres", "ANALYZE people").apply()
