import { defineMigration, type SequenceDef } from "@migr/sdk";

/** created is how the sequence counts when it is first stood up, stated down to its last attribute. */
const created: SequenceDef = {
  start: 1000n,
  increment: -5n,
  min: -100n,
  max: 1000000n,
  cache: 20n,
  cycle: true,
};

/** restated is how the sequence counts after the alter, which reserves more and steps further. */
const restated: SequenceDef = {
  start: 1000n,
  increment: -10n,
  min: -100n,
  max: 1000000n,
  cache: 50n,
  cycle: true,
};

/** CountInvoices is the fixture for the sequence operations irVersion 4 added: create, alter and drop. */
export default defineMigration({
  async up(s) {
    await s.sequence("invoice_numbers").create(created).alter(restated).was(created).apply();
  },
  async down(s) {
    await s.sequence("invoice_numbers").alter(created).was(restated).drop().was(created).apply();
  },
});
