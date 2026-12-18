from migr import t


def up(s):
    s.table("people").add_column("note", t.text()).null().apply()
