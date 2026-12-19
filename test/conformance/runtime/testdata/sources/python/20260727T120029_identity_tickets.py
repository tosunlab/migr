from migr import Column, TableDef, t


def up(s):
    s.create_table("tickets").column("id", t.int64()).identity().column(
        "title", t.string(255)
    ).primary_key("id").apply()

    s.create_table("events").column("id", t.int64()).identity_always().column(
        "label", t.string(255)
    ).primary_key("id").apply()

    s.table("tickets").add_column("reference", t.int64()).identity().apply()


def down(s):
    s.table("tickets").drop_column("reference").was(
        Column(name="reference", type=t.int64(), identity="by_default")
    ).apply()

    s.table("events").drop().was(
        TableDef(
            columns=[
                Column(name="id", type=t.int64(), identity="always"),
                Column(name="label", type=t.string(255)),
            ],
            primary_key=["id"],
        )
    ).apply()

    s.table("tickets").drop().was(
        TableDef(
            columns=[
                Column(name="id", type=t.int64(), identity="by_default"),
                Column(name="title", type=t.string(255)),
            ],
            primary_key=["id"],
        )
    ).apply()
