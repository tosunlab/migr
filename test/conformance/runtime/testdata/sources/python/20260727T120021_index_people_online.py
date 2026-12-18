from migr import SHADOW_TABLE, columns

online = SHADOW_TABLE


def up(s):
    s.table("people").add_index("idx_people_region", "region").apply()


def down(s):
    s.table("people").drop_index("idx_people_region").was(columns("region")).apply()
