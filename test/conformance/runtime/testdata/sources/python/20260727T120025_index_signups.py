from migr import IndexDef, columns, expr, key


def up(s):
    s.table("people").add_index("uq_people_live_email", "email").where(
        "deleted_at IS NULL"
    ).unique().apply()

    s.table("people").add_index_on(
        "idx_people_lower_email", key("id"), expr("lower(email)")
    ).apply()


def down(s):
    s.table("people").drop_index("idx_people_lower_email").was(
        IndexDef(keys=[key("id"), expr("lower(email)")])
    ).apply()

    s.table("people").drop_index("uq_people_live_email").was(
        IndexDef(columns=["email"], where="deleted_at IS NULL", unique=True)
    ).apply()
