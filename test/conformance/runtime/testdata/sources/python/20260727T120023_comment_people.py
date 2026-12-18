def up(s):
    s.table("people").comment("everyone who signed up").was_none().comment_column(
        "note", "a note about the account"
    ).was("the note").apply()


def down(s):
    s.table("people").comment_column("note", "the note").was(
        "a note about the account"
    ).uncomment().was("everyone who signed up").apply()
