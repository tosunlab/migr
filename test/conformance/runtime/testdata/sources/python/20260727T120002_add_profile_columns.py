from migr import Column, literal, t

dependencies = ["20260727T120001"]


def up(s):
    s.table("users").add_column("bio", t.text()).null().add_column(
        "tier", t.string(16)
    ).default(literal("free")).alter_column("email").type(t.string(320)).was_type(
        t.string(255)
    ).apply()


def down(s):
    s.table("users").alter_column("email").type(t.string(255)).was_type(
        t.string(320)
    ).drop_column("tier").was(
        Column(name="tier", type=t.string(16), default=literal("free"))
    ).drop_column("bio").was(Column(name="bio", type=t.text(), nullable=True)).apply()
