from migr import columns


def up(s):
    s.table("people").add_index("idx_people_tier", "tier").add_unique(
        "uq_people_address", "address"
    ).apply()


def down(s):
    s.table("people").drop_unique("uq_people_address").was(columns("address")).drop_index(
        "idx_people_tier"
    ).was(columns("tier")).apply()
