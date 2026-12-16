import { defineMigration, t } from "@migr/sdk";

/**
 * GeneratedLedgers is the fixture for generated columns, which irVersion 4 added to a Column: a
 * created table with a stored one, an added virtual one, and the drops that record each.
 */
export default defineMigration({
  async up(s) {
    await s
      .createTable("ledgers")
      .column("id", t.uuid())
      .column("price", t.int64())
      .column("tax", t.int64())
      .generatedStored("price / 5")
      .primaryKey("id")
      .apply();

    await s
      .table("ledgers")
      .addColumn("double_price", t.int64())
      .null()
      .generatedVirtual("price * 2")
      .apply();
  },
  async down(s) {
    await s
      .table("ledgers")
      .dropColumn("double_price")
      .was({
        name: "double_price",
        type: t.int64(),
        nullable: true,
        generated: { expression: "price * 2", storage: "virtual" },
      })
      .apply();

    await s
      .table("ledgers")
      .drop()
      .was({
        columns: [
          { name: "id", type: t.uuid() },
          { name: "price", type: t.int64() },
          { name: "tax", type: t.int64(), generated: { expression: "price / 5", storage: "stored" } },
        ],
        primary_key: ["id"],
      })
      .apply();
  },
});
