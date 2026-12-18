from migr import CheckDef

expression = "total >= 0 AND note <> 'a&b' AND label <> 'naïve — \"ok\"'"
query = "SELECT id FROM orders WHERE total < 100 AND note <> 'a&b'"


def up(s):
    s.table("orders").add_check("ck_orders_sane", expression).apply()
    s.view("small_orders").create(query).apply()


def down(s):
    s.view("small_orders").drop().was(query).apply()
    s.table("orders").drop_check("ck_orders_sane").was(CheckDef(expression=expression)).apply()
