import assert from "node:assert/strict";
import { test } from "node:test";

import { check } from "./check.ts";
import { encode } from "./operation.ts";
import type { Host, Window } from "./schema.ts";
import { newSchema, operationSince } from "./schema.ts";
import { t } from "./type.ts";
import { IR_VERSION } from "./version.ts";

// A comment is also a field, not a kind: create_table, add_column and their from-definitions carry
// one inline, so the version an operation needs is read from the operation rather than its kind.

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

test("an inline comment raises the version to four", () => {
  assert.equal(
    operationSince({ op: "create_table", table: "t", columns: [{ name: "c", type: t.text() }] }),
    1,
  );
  assert.equal(
    operationSince({
      op: "create_table",
      table: "t",
      columns: [{ name: "c", type: t.text() }],
      comment: "who",
    }),
    4,
  );
  assert.equal(
    operationSince({
      op: "create_table",
      table: "t",
      columns: [{ name: "c", type: t.text(), comment: "name" }],
    }),
    4,
  );
  assert.equal(
    operationSince({
      op: "add_column",
      table: "t",
      column: { name: "c", type: t.text(), comment: "added" },
    }),
    4,
  );
  assert.equal(
    operationSince({
      op: "drop_table",
      table: "t",
      from: { columns: [{ name: "c", type: t.text() }], comment: "was" },
    }),
    4,
  );
  assert.ok(
    IR_VERSION >= 4,
    "this SDK emits inline comments, so it must say it emits irVersion 4",
  );
});

test("the builder gives a new table and its columns a comment inline", async () => {
  const { schema, sent } = window(IR_VERSION);

  await schema
    .createTable("users")
    .commented("everyone who can sign in")
    .column("id", t.uuid())
    .column("email", t.string(255))
    .commented("where receipts go")
    .primaryKey("id")
    .apply();

  assert.equal(
    JSON.stringify(sent[0]),
    '{"op":"create_table","table":"users","columns":[{"name":"id","type":"uuid","nullable":false},' +
      '{"name":"email","type":"string(255)","nullable":false,"comment":"where receipts go"}],' +
      '"primary_key":["id"],"comment":"everyone who can sign in"}',
  );
});

test("the builder gives an added column a comment inline", async () => {
  const { schema, sent } = window(IR_VERSION);

  await schema
    .table("users")
    .addColumn("plan", t.string(32))
    .null()
    .commented("the tier")
    .apply();

  assert.equal(
    JSON.stringify(sent[0]),
    '{"op":"add_column","table":"users","column":' +
      '{"name":"plan","type":"string(32)","nullable":true,"comment":"the tier"}}',
  );
});

test("an empty inline comment is refused, in the object and in its from-definition", () => {
  assert.throws(
    () =>
      check({
        op: "create_table",
        table: "t",
        columns: [{ name: "c", type: t.text() }],
        comment: "",
      }),
    /"comment" is empty/,
  );
  assert.throws(
    () =>
      check({
        op: "create_table",
        table: "t",
        columns: [{ name: "c", type: t.text(), comment: "" }],
      }),
    /"comment" is empty/,
  );
  assert.throws(
    () =>
      check({ op: "add_column", table: "t", column: { name: "c", type: t.text(), comment: "" } }),
    /"comment" is empty/,
  );
  assert.throws(
    () =>
      check({
        op: "drop_table",
        table: "t",
        from: { columns: [{ name: "c", type: t.text() }], comment: "" },
      }),
    /"from.comment" is empty/,
  );
});

test("an inline comment against an engine reading irVersion 3 is refused before it is sent", async () => {
  const { schema, sent } = window(3);

  await assert.rejects(
    schema.createTable("users").commented("everyone").column("id", t.uuid()).apply(),
    /create_table carrying a comment, which needs irVersion 4, and the engine stated 3/,
  );
  assert.deepEqual(sent, []);
});

test("a comment on a new object is one operation, never a create and a set_comment", () => {
  assert.equal(
    encode({
      op: "create_table",
      table: "t",
      columns: [{ name: "c", type: t.text() }],
      comment: "x",
    }),
    '{"op":"create_table","table":"t","columns":[{"name":"c","type":"text","nullable":false}],"comment":"x"}',
  );
});
