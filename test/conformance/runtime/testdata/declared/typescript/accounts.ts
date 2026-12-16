// The declared-schema conformance fixture expressed in TypeScript.
//
// One declaration per file, default-exporting a defineSchema result, which the loader runs in
// filename order with the same Schema a migration gets.

import { defineSchema, t } from "@migr/sdk";

export default defineSchema(async (s) => {
  await s.createTable("accounts").column("id", t.uuid()).column("email", t.string(255)).primaryKey("id").apply();

  await s.table("accounts").addIndex("idx_accounts_email", "email").apply();
});
