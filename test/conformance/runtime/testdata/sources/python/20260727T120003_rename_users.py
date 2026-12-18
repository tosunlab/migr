def up(s):
    s.table("users").rename_to("people").rename_column("email", "address").apply()


def down(s):
    s.table("people").rename_column("address", "email").rename_to("users").apply()
