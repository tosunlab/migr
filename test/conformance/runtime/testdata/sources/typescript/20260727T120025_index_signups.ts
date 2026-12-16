import { defineMigration, expr, key } from "@migr/sdk";

/**
 * IndexSignups is the fixture for the index fields irVersion 4 added: a partial unique index, an
 * expression index, and the drops that record each so the reverse rebuilds it.
 */
export default defineMigration({
  async up(s) {
    await s
      .table("people")
      .addIndex("uq_people_live_email", "email")
      .where("deleted_at IS NULL")
      .unique()
      .apply();

    await s
      .table("people")
      .addIndexOn("idx_people_lower_email", key("id"), expr("lower(email)"))
      .apply();
  },
  async down(s) {
    await s
      .table("people")
      .dropIndex("idx_people_lower_email")
      .was({ keys: [key("id"), expr("lower(email)")] })
      .apply();

    await s
      .table("people")
      .dropIndex("uq_people_live_email")
      .was({ columns: ["email"], where: "deleted_at IS NULL", unique: true })
      .apply();
  },
});
