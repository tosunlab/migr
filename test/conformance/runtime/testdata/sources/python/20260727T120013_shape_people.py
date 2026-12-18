from migr import literal, t

irreversible = "every operation here writes rows, and what they replaced is recorded nowhere"


def up(s):
    s.table("people").backfill("nickname", t.string(64), literal("anonymous")).transform(
        "email_key", t.string(255), "email", "lower"
    ).copy_into(
        "people_archive", {"from": "id", "to": "id"}, {"from": "email", "to": "email"}
    ).apply()
