import assert from "node:assert/strict";
import { test } from "node:test";

import { check } from "./check.ts";
import { defineSchema } from "./declare.ts";
import type { CreateExtension, Operation } from "./operation.ts";
import { encode } from "./operation.ts";
import type { Host, Schema } from "./schema.ts";
import { newSchema } from "./schema.ts";

// An extension's version is a single optional string: absent for the server's default, stated
// otherwise, and never empty or padded.

test("an extension installs at the server default when no version is stated", () => {
  const op: CreateExtension = { op: "create_extension", extension: "pgcrypto" };

  assert.equal(encode(op), '{"op":"create_extension","extension":"pgcrypto"}');
});

test("an extension states the version it is installed at, inline", () => {
  const op: CreateExtension = { op: "create_extension", extension: "hstore", version: "1.4" };

  assert.equal(encode(op), '{"op":"create_extension","extension":"hstore","version":"1.4"}');
});

test("an empty or padded version is refused", () => {
  for (const version of ["", " 1.4", "1.4 "]) {
    assert.throws(
      () => check({ op: "create_extension", extension: "hstore", version } as Operation),
      /empty or padded/,
      `check accepted ${JSON.stringify(version)}`,
    );
  }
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

test("the builder records whether a drop was at the server's default or a stated version", async () => {
  const emitted: unknown[] = [];
  const schema = recordingSchema(emitted);

  await schema.extension("hstore").drop().was("1.3").apply();
  await schema.extension("pgcrypto").drop().wasDefault().apply();

  assert.deepEqual(emitted, [
    { op: "drop_extension", extension: "hstore", from: { version: "1.3" } },
    { op: "drop_extension", extension: "pgcrypto", from: {} },
  ]);
});

test("a declaration may create an extension", async () => {
  const emitted: unknown[] = [];

  const declaration = defineSchema(async (s) => {
    await s.extension("hstore").createVersion("1.4").apply();
  });

  await declaration.declare(recordingSchema(emitted));

  assert.deepEqual(emitted, [{ op: "create_extension", extension: "hstore", version: "1.4" }]);
});
