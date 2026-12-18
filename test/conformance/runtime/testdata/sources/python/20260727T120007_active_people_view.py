def up(s):
    s.view("active_people").create("SELECT id, address FROM people WHERE tier = 'paid'").apply()
    s.view("recent_people").replace("SELECT id FROM people ORDER BY created_at DESC").was(
        "SELECT id FROM people"
    ).apply()


def down(s):
    s.view("recent_people").drop().was("SELECT id FROM people ORDER BY created_at DESC").apply()
    s.view("active_people").drop().was(
        "SELECT id, address FROM people WHERE tier = 'paid'"
    ).apply()
