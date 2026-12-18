def up(s):
    s.extension("hstore").create_version("1.4").apply()
    s.extension("pgcrypto").create().apply()


def down(s):
    s.extension("pgcrypto").drop().was_default().apply()
    s.extension("hstore").drop().was("1.4").apply()
