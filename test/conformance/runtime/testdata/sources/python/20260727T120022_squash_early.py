from migr import columns

replaces = ["20260101T090000", "20260102T090000"]


def up(s):
    s.table("people").add_index("idx_people_name", "name").apply()


def down(s):
    s.table("people").drop_index("idx_people_name").was(columns("name")).apply()
