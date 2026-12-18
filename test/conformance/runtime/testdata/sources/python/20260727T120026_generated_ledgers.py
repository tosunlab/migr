from migr import Column, Generated, TableDef, t


def up(s):
    s.create_table("ledgers").column("id", t.uuid()).column("price", t.int64()).column(
        "tax", t.int64()
    ).generated_stored("price / 5").primary_key("id").apply()

    s.table("ledgers").add_column("double_price", t.int64()).null().generated_virtual(
        "price * 2"
    ).apply()


def down(s):
    s.table("ledgers").drop_column("double_price").was(
        Column(
            name="double_price",
            type=t.int64(),
            nullable=True,
            generated=Generated(expression="price * 2", storage="virtual"),
        )
    ).apply()

    s.table("ledgers").drop().was(
        TableDef(
            columns=[
                Column(name="id", type=t.uuid()),
                Column(name="price", type=t.int64()),
                Column(
                    name="tax",
                    type=t.int64(),
                    generated=Generated(expression="price / 5", storage="stored"),
                ),
            ],
            primary_key=["id"],
        )
    ).apply()
