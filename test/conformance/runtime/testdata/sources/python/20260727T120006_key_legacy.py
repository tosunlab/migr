from migr import columns


def up(s):
    s.table("legacy").add_primary_key("pk_legacy", "id").apply()


def down(s):
    s.table("legacy").drop_primary_key("pk_legacy").was(columns("id")).apply()
