import { defineSchema, t } from "@migr/sdk";

export default defineSchema(async (s) => {
  await s.createTable("members").column("id", t.uuid()).column("account_id", t.uuid()).primaryKey("id").apply();

  await s
    .table("members")
    .addForeignKey("fk_members_account", ["account_id"], "accounts", ["id"])
    .apply();

  await s.view("active_members").create("SELECT id, email FROM accounts").apply();
});
