from migr import t


def declare(s):
    s.create_table("accounts").column("id", t.uuid()).column(
        "email", t.string(255)
    ).primary_key("id").apply()

    s.table("accounts").add_index("idx_accounts_email", "email").apply()
