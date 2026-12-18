from migr import t


def declare(s):
    s.create_table("members").column("id", t.uuid()).column(
        "account_id", t.uuid()
    ).primary_key("id").apply()

    s.table("members").add_foreign_key(
        "fk_members_account", ["account_id"], "accounts", ["id"]
    ).apply()

    s.view("active_members").create("SELECT id, email FROM accounts").apply()
