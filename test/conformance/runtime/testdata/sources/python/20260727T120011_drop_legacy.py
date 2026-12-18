irreversible = "the rows in legacy are not recorded anywhere; restore from a backup"


def up(s):
    s.table("legacy").drop().apply()
