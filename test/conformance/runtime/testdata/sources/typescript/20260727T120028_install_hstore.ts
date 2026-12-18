import { defineMigration } from "@migr/sdk";

/** InstallHstore is the fixture for the extension operations irVersion 4 added: create and drop. */
export default defineMigration({
  async up(s) {
    await s.extension("hstore").createVersion("1.4").apply();
    await s.extension("pgcrypto").create().apply();
  },
  async down(s) {
    await s.extension("pgcrypto").drop().wasDefault().apply();
    await s.extension("hstore").drop().was("1.4").apply();
  },
});
