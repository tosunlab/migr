from migr import replace_column, t

migration = replace_column("accounts", "email", t.string(255)).with_(t.string(320)).contract()
