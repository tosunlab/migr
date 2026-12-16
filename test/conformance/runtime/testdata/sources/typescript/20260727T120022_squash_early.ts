import { columns, defineMigration } from "@migr/sdk";

/** SquashEarly is the fixture for the squash declaration, which every SDK reports identically. */
export default defineMigration({
  replaces: ["20260101T090000", "20260102T090000"],
  async up(s) {
    await s.table("people").addIndex("idx_people_name", "name").apply();
  },
  async down(s) {
    await s.table("people").dropIndex("idx_people_name").was(columns("name")).apply();
  },
});
