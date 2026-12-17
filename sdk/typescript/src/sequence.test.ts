import assert from "node:assert/strict";
import { test } from "node:test";

import { check } from "./check.ts";
import { defineSchema } from "./declare.ts";
import type { CreateSequence, Operation } from "./operation.ts";
import { decode, encode } from "./operation.ts";
import type { Host, Schema } from "./schema.ts";
import { newSchema } from "./schema.ts";

// A sequence attribute may reach this copy as a number, which the encoder accepts; a check that
// compared bigint literals would let a number slip past the rule a bigint is held to. Every check
// normalises to bigint first, so a number and a bigint of the same value are refused the same.

test("a sequence attribute given as a number is held to the same rules as a bigint", () => {
  assert.throws(
    () => check({ op: "create_sequence", sequence: "s", increment: 0 } as unknown as Operation),
    /never moves/,
    "an increment of the number 0 was not refused",
  );

  assert.throws(
    () =>
      check({
        op: "alter_sequence",
        sequence: "s",
        set: { cache: 5 },
        from: { cache: 5n },
      } as unknown as Operation),
    /nothing to alter/,
    "the number 5 and the bigint 5 were not compared equal",
  );
});

// The engine's own extreme is what an absent bound means, so stating it explicitly changes nothing:
// an ascending max of 2^63-1 or a descending min of -2^63 counts as leaving the bound out.

test("stating the engine's own extreme counts as leaving the bound out", () => {
  assert.throws(
    () =>
      check({
        op: "alter_sequence",
        sequence: "s",
        set: { max: 9223372036854775807n },
        from: {},
      } as unknown as Operation),
    /nothing to alter/,
    "an ascending max at the top of int64 was treated as a change",
  );

  assert.throws(
    () =>
      check({
        op: "alter_sequence",
        sequence: "s",
        set: { increment: -1n, min: -9223372036854775808n },
        from: { increment: -1n },
      } as unknown as Operation),
    /nothing to alter/,
    "a descending min at the bottom of int64 was treated as a change",
  );
});

test("an alter_sequence that states no set is refused on decode, as set is required", () => {
  assert.throws(
    () => decode({ op: "alter_sequence", sequence: "s", from: { start: "1" } }),
    /set/,
    "decoding accepted an alter that states no set",
  );
});

// A sequence attribute is an int64, which JavaScript cannot hold in a number without losing the far
// reaches of its range. It travels as a canonical decimal string, and this copy accepts a bigint or
// a safe-integer number and returns a bigint.

test("a sequence bound at the far end of int64 travels and returns exactly", () => {
  const op: CreateSequence = {
    op: "create_sequence",
    sequence: "s",
    min: -9223372036854775808n,
    max: 9223372036854775807n,
  };

  const document = encode(op);

  assert.equal(
    document,
    '{"op":"create_sequence","sequence":"s","min":"-9223372036854775808","max":"9223372036854775807"}',
  );

  const back = decode(JSON.parse(document)) as CreateSequence;

  assert.equal(back.min, -9223372036854775808n);
  assert.equal(back.max, 9223372036854775807n);
});

test("a sequence attribute given as a safe-integer number emits a decimal string", () => {
  const op = { op: "create_sequence", sequence: "s", start: 1000 } as unknown as CreateSequence;

  assert.equal(encode(op), '{"op":"create_sequence","sequence":"s","start":"1000"}');
});

test("a sequence attribute given as an unsafe number is refused", () => {
  const op = {
    op: "create_sequence",
    sequence: "s",
    start: 2 ** 60,
  } as unknown as CreateSequence;

  assert.throws(() => encode(op), /is not an integer a sequence can count by/);
});

test("a sequence attribute beyond int64 is refused on the way out", () => {
  const op: CreateSequence = { op: "create_sequence", sequence: "s", max: 9223372036854775808n };

  assert.throws(() => encode(op), /does not fit in a 64-bit integer/);
});

test("a sequence attribute that is not a canonical decimal is refused on the way in", () => {
  for (const start of ["0100", "-0", "+5", "1.0", "ten"]) {
    assert.throws(
      () => decode({ op: "create_sequence", sequence: "s", start }),
      /canonical decimal integer/,
      `decoding accepted ${JSON.stringify(start)}`,
    );
  }
});

test("a sequence string beyond int64 is refused on the way in", () => {
  assert.throws(
    () => decode({ op: "create_sequence", sequence: "s", max: "9223372036854775808" }),
    /does not fit in a 64-bit integer/,
  );
});

/** recordingSchema opens a Schema that keeps the operations a declaration emits through it. */
function recordingSchema(emitted: unknown[]): Schema {
  const host: Host = {
    call: async <R>(_method: string, params: unknown): Promise<R> => {
      const { operations } = params as { operations: unknown[] };

      emitted.push(...operations);

      return { recorded: operations.length } as R;
    },
    notify: () => undefined,
  };

  return newSchema(
    {
      migration: "20260727T153000",
      direction: "up",
      mode: "apply",
      signal: new AbortController().signal,
    },
    host,
  );
}

test("a declaration may create a sequence", async () => {
  const emitted: unknown[] = [];

  const declaration = defineSchema(async (s) => {
    await s.sequence("invoice_numbers").create({ start: 1000n, cache: 20n }).apply();
  });

  await declaration.declare(recordingSchema(emitted));

  assert.deepEqual(emitted, [
    { op: "create_sequence", sequence: "invoice_numbers", start: "1000", cache: "20" },
  ]);
});
