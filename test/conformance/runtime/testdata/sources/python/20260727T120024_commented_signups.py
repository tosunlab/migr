from migr import Column, TableDef, t


def up(s):
    s.create_table("signups").commented("everyone who signed up").column(
        "id", t.uuid()
    ).column("email", t.string(255)).commented("where receipts go").primary_key("id").apply()

    s.table("signups").add_column("plan", t.string(32)).null().commented("the tier").apply()


def down(s):
    s.table("signups").drop_column("plan").was(
        Column(name="plan", type=t.string(32), nullable=True, comment="the tier")
    ).apply()

    s.table("signups").drop().was(
        TableDef(
            columns=[
                Column(name="id", type=t.uuid()),
                Column(name="email", type=t.string(255), comment="where receipts go"),
            ],
            primary_key=["id"],
            comment="everyone who signed up",
        )
    ).apply()
