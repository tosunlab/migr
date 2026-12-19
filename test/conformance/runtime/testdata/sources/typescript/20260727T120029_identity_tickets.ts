import { defineMigration, t } from "@migr/sdk";

/**
 * IdentityTickets is the fixture for identity columns, which irVersion 4 added to a Column: a created
 * table with a by_default key, one with an always key, an added identity column, and the drops that
 * record each.
 */
export default defineMigration({
  async up(s) {
    await s
      .createTable("tickets")
      .column("id", t.int64())
      .identity()
      .column("title", t.string(255))
      .primaryKey("id")
      .apply();

    await s
      .createTable("events")
      .column("id", t.int64())
      .identityAlways()
      .column("label", t.string(255))
      .primaryKey("id")
      .apply();

    await s.table("tickets").addColumn("reference", t.int64()).identity().apply();
  },
  async down(s) {
    await s
      .table("tickets")
      .dropColumn("reference")
      .was({
        name: "reference",
        type: t.int64(),
        nullable: false,
        identity: "by_default",
      })
      .apply();

    await s
      .table("events")
      .drop()
      .was({
        columns: [
          { name: "id", type: t.int64(), nullable: false, identity: "always" },
          { name: "label", type: t.string(255) },
        ],
        primary_key: ["id"],
      })
      .apply();

    await s
      .table("tickets")
      .drop()
      .was({
        columns: [
          { name: "id", type: t.int64(), nullable: false, identity: "by_default" },
          { name: "title", type: t.string(255) },
        ],
        primary_key: ["id"],
      })
      .apply();
  },
});
