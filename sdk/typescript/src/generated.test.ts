import assert from "node:assert/strict";
import { test } from "node:test";

import { check } from "./check.ts";
import { encode } from "./operation.ts";
import type { Host, Window } from "./schema.ts";
import { newSchema, operationSince } from "./schema.ts";
import { t } from "./type.ts";
import { IR_VERSION } from "./version.ts";

// generated is a field on Column, not a kind: create_table, add_column and the drops that record a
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

test("a generated column raises the version to four", () => {
  assert.equal(
    operationSince({ op: "add_column", table: "t", column: { name: "c", type: t.text() } }),
    1,
  );
  assert.equal(
    operationSince({
      op: "add_column",
      table: "t",
      column: {
        name: "c",
        type: t.text(),
        generated: { expression: "lower(x)", storage: "stored" },
      },
    }),
    4,
  );
  assert.equal(
    operationSince({
      op: "create_table",
      table: "t",
      columns: [
        { name: "x", type: t.text() },
        { name: "c", type: t.text(), generated: { expression: "lower(x)", storage: "virtual" } },
      ],
    }),
    4,
  );
  assert.ok(
    IR_VERSION >= 4,
    "this SDK emits generated columns, so it must say it emits irVersion 4",
  );
});

test("the builder generates a stored column of a new table", async () => {
  const { schema, sent } = window(IR_VERSION);

  await schema
    .createTable("sales")
    .column("price", t.int64())
    .column("tax", t.int64())
    .generatedStored("price * 0.2")
    .primaryKey("price")
    .apply();

  assert.equal(
    JSON.stringify(sent[0]),
    '{"op":"create_table","table":"sales","columns":[{"name":"price","type":"int64","nullable":false},' +
      '{"name":"tax","type":"int64","nullable":false,"generated":{"expression":"price * 0.2","storage":"stored"}}],' +
      '"primary_key":["price"]}',
  );
});

test("the builder generates a virtual added column", async () => {
  const { schema, sent } = window(IR_VERSION);

  await schema
    .table("users")
    .addColumn("initials", t.string(4))
    .null()
    .generatedVirtual("left(name, 1)")
    .apply();

  assert.equal(
    JSON.stringify(sent[0]),
    '{"op":"add_column","table":"users","column":{"name":"initials","type":"string(4)","nullable":true,' +
      '"generated":{"expression":"left(name, 1)","storage":"virtual"}}}',
  );
});

test("a generated column that also states a default is refused", () => {
  assert.throws(
    () =>
      check({
        op: "add_column",
        table: "t",
        column: {
          name: "c",
          type: t.text(),
          default: { literal: "x" },
          generated: { expression: "lower(x)", storage: "stored" },
        },
      }),
    /takes no default/,
  );
});

test("a generated column names what it computes and where it keeps it", () => {
  assert.throws(
    () =>
      check({
        op: "add_column",
        table: "t",
        column: { name: "c", type: t.text(), generated: { expression: "  ", storage: "stored" } },
      }),
    /generated.expression is required/,
  );
  assert.throws(
    () =>
      check({
        op: "add_column",
        table: "t",
        column: {
          name: "c",
          type: t.text(),
          generated: { expression: "lower(x)", storage: "cached" as never },
        },
      }),
    /neither/,
  );
});

test("a generated column against an engine reading irVersion 3 is refused before it is sent", async () => {
  const { schema, sent } = window(3);

  await assert.rejects(
    schema
      .table("users")
      .addColumn("initials", t.string(4))
      .generatedVirtual("left(name, 1)")
      .apply(),
    /add_column carrying a generated column, which needs irVersion 4, and the engine stated 3/,
  );
  assert.deepEqual(sent, []);
});

test("a stored generated column is one operation, not a column and an alter", () => {
  assert.equal(
    encode({
      op: "add_column",
      table: "t",
      column: {
        name: "c",
        type: t.text(),
        generated: { expression: "lower(x)", storage: "stored" },
      },
    }),
    '{"op":"add_column","table":"t","column":{"name":"c","type":"text","nullable":false,' +
      '"generated":{"expression":"lower(x)","storage":"stored"}}}',
  );
});
