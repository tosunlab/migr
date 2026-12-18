"""Create the authors table, with an authored down that drops it."""

from migr import Column, TableDef, t


def up(s):
    (
        s.create_table("authors")
        .column("id", t.int64())
        .column("name", t.string(255))
        .primary_key("id")
        .apply()
    )


def down(s):
    (
        s.table("authors")
        .drop()
        .was(
            TableDef(
                columns=[
                    Column(name="id", type=t.int64()),
                    Column(name="name", type=t.string(255)),
                ],
                primary_key=["id"],
            )
        )
        .apply()
    )
