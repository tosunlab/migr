import assert from "node:assert/strict";
import { test } from "node:test";

import { check } from "./check.ts";
import { encode } from "./operation.ts";
import type { Host, Window } from "./schema.ts";
import { newSchema, operationSince } from "./schema.ts";
import { t } from "./type.ts";
import { IR_VERSION } from "./version.ts";

// identity is a field on Column, not a kind: create_table, add_column and the drops that record a
// column carry it, so the version an operation needs is read from the operation, not its kind.

/** window opens a migration's window over a sink, against an engine stating one irVersion. */
function window(irVersion: number): { schema: Window; sent: unknown[] } {
  const sent: unknown[] = [];
  const host: Host = {
    call: async <R>(_method: string, params: unknown): Promise<R> => {
      const { operations } = params as { operations: unknown[] };

      sent.push(...operations);

      return { recorded: operations.length } as R;
    },
    notify: () => undefined,
  };

  const schema = newSchema(
    {
      migration: "20260727T153000",
      direction: "up",
      mode: "apply",
      signal: new AbortController().signal,
      irVersion,
    },
    host,
  );

  return { schema, sent };
}

test("an identity column raises the version to four", () => {
  assert.equal(
    operationSince({ op: "add_column", table: "t", column: { name: "c", type: t.int64() } }),
    1,
  );
  assert.equal(
    operationSince({
      op: "add_column",
      table: "t",
      column: { name: "id", type: t.int64(), identity: "always" },
    }),
    4,
  );
  assert.equal(
    operationSince({
      op: "create_table",
      table: "t",
      columns: [{ name: "id", type: t.int64(), identity: "by_default" }],
    }),
    4,
  );
  assert.ok(
    IR_VERSION >= 4,
    "this SDK emits identity columns, so it must say it emits irVersion 4",
  );
});

test("the builder numbers an identity key of a new table", async () => {
  const { schema, sent } = window(IR_VERSION);

  await schema
    .createTable("tickets")
    .column("id", t.int64())
    .identity()
    .column("title", t.string(255))
    .primaryKey("id")
    .apply();

  assert.equal(
    JSON.stringify(sent[0]),
    '{"op":"create_table","table":"tickets","columns":[{"name":"id","type":"int64","nullable":false,"identity":"by_default"},' +
      '{"name":"title","type":"string(255)","nullable":false}],"primary_key":["id"]}',
  );
});

test("the builder numbers an always-identity added column", async () => {
  const { schema, sent } = window(IR_VERSION);

  await schema.table("users").addColumn("number", t.int64()).identityAlways().apply();

  assert.equal(
    JSON.stringify(sent[0]),
    '{"op":"add_column","table":"users","column":{"name":"number","type":"int64","nullable":false,"identity":"always"}}',
  );
});

test("an identity column names its counter legally", () => {
  assert.throws(
    () =>
      check({
        op: "add_column",
        table: "t",
        column: { name: "id", type: t.int64(), identity: "sometimes" as never },
      }),
    /neither/,
  );
  assert.throws(
    () =>
      check({
        op: "add_column",
        table: "t",
        column: { name: "id", type: t.text(), identity: "by_default" },
      }),
    /numbers an int16, int32 or int64/,
  );
  assert.throws(
    () =>
      check({
        op: "add_column",
        table: "t",
        column: { name: "id", type: t.int64(), nullable: true, identity: "by_default" },
      }),
    /cannot be nullable/,
  );
  assert.throws(
    () =>
      check({
        op: "add_column",
        table: "t",
        column: {
          name: "id",
          type: t.int64(),
          default: { literal: "1" },
          identity: "by_default",
        },
      }),
    /takes no default/,
  );
  assert.throws(
    () =>
      check({
        op: "add_column",
        table: "t",
        column: {
          name: "id",
          type: t.int64(),
          identity: "by_default",
          generated: { expression: "x", storage: "stored" },
        },
      }),
    /either generated or an identity/,
  );
});

test("an identity column against an engine reading irVersion 3 is refused before it is sent", async () => {
  const { schema, sent } = window(3);

  await assert.rejects(
    schema.table("users").addColumn("number", t.int64()).identity().apply(),
    /add_column carrying an identity column, which needs irVersion 4, and the engine stated 3/,
  );
  assert.deepEqual(sent, []);
});

test("an identity column is one operation, not a column and an alter", () => {
  assert.equal(
    encode({
      op: "add_column",
      table: "t",
      column: { name: "id", type: t.int64(), identity: "by_default" },
    }),
    '{"op":"add_column","table":"t","column":{"name":"id","type":"int64","nullable":false,"identity":"by_default"}}',
  );
});
