from migr import Column, TableDef, call, t


def up(s):
    s.create_table("users").column("id", t.uuid()).column("email", t.string(255)).column(
        "created_at", t.timestamptz()
    ).null().default(call("current_timestamp")).primary_key("id").apply()


def down(s):
    s.table("users").drop().was(
        TableDef(
            columns=[
                Column(name="id", type=t.uuid()),
                Column(name="email", type=t.string(255)),
                Column(
                    name="created_at",
                    type=t.timestamptz(),
                    nullable=True,
                    default=call("current_timestamp"),
                ),
            ],
            primary_key=["id"],
        )
    ).apply()
