from migr import literal, replace_column, t

migration = (
    replace_column("accounts", "handle", t.string(64))
    .was_null()
    .was_default(literal("anon"))
    .rename_to("login")
    .default(literal("guest"))
    .through("lower")
    .contract()
)
