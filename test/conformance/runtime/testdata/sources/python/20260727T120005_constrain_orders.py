from migr import CheckDef, ForeignKeyDef


def up(s):
    s.table("orders").add_check("ck_orders_total", "total >= 0").add_foreign_key(
        "fk_orders_person", ["person_id"], "people", ["id"]
    ).on_delete("cascade").on_update("restrict").apply()


def down(s):
    s.table("orders").drop_foreign_key("fk_orders_person").was(
        ForeignKeyDef(
            columns=["person_id"],
            references_table="people",
            references_columns=["id"],
            on_delete="cascade",
            on_update="restrict",
        )
    ).drop_check("ck_orders_total").was(CheckDef(expression="total >= 0")).apply()
