import { defineMigration } from "@migr/sdk";

/** CommentPeople is the fixture for set_comment, which irVersion 4 added, over a table and a column. */
export default defineMigration({
  async up(s) {
    await s
      .table("people")
      .comment("everyone who signed up")
      .wasNone()
      .commentColumn("note", "a note about the account")
      .was("the note")
      .apply();
  },
  async down(s) {
    await s
      .table("people")
      .commentColumn("note", "the note")
      .was("a note about the account")
      .uncomment()
      .was("everyone who signed up")
      .apply();
  },
});
