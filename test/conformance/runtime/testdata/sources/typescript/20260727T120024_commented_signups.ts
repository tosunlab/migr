import { defineMigration, t } from "@migr/sdk";

/**
 * CommentedSignups is the fixture for comments carried inline, which irVersion 4 added to the
 * definitions themselves: a created table and an added column name their comments, and the drops
 * that undo them record what they were.
 */
export default defineMigration({
  async up(s) {
    await s
      .createTable("signups")
      .commented("everyone who signed up")
      .column("id", t.uuid())
      .column("email", t.string(255))
      .commented("where receipts go")
      .primaryKey("id")
      .apply();

    await s.table("signups").addColumn("plan", t.string(32)).null().commented("the tier").apply();
  },
  async down(s) {
    await s
      .table("signups")
      .dropColumn("plan")
      .was({ name: "plan", type: t.string(32), nullable: true, comment: "the tier" })
      .apply();

    await s
      .table("signups")
      .drop()
      .was({
        columns: [
          { name: "id", type: t.uuid() },
          { name: "email", type: t.string(255), comment: "where receipts go" },
        ],
        primary_key: ["id"],
        comment: "everyone who signed up",
      })
      .apply();
  },
});
