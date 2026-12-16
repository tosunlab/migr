import assert from "node:assert/strict";
import { test } from "node:test";

import { columns, expr, key } from "./builder.ts";
import { check } from "./check.ts";
import { encode } from "./operation.ts";
import type { Host, Window } from "./schema.ts";
import { newSchema, operationSince } from "./schema.ts";
import { IR_VERSION } from "./version.ts";

// keys, where and unique are irVersion 4's additions to add_index: fields, not a kind, so the
// version an operation needs is read from the operation rather than from its kind alone.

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

test("an extended index raises the version to four", () => {
  assert.equal(operationSince({ op: "add_index", table: "t", name: "i", columns: ["c"] }), 1);
  assert.equal(
    operationSince({ op: "add_index", table: "t", name: "i", columns: ["c"], where: "a > 0" }),
    4,
  );
  assert.equal(
    operationSince({
      op: "add_index",
      table: "t",
      name: "i",
      keys: [{ expression: "lower(c)" }],
    }),
    4,
  );
  assert.equal(
    operationSince({
      op: "drop_index",
      table: "t",
      name: "i",
      from: { keys: [{ expression: "lower(c)" }] },
    }),
    4,
  );
  assert.ok(
    IR_VERSION >= 4,
    "this SDK emits extended indexes, so it must say it emits irVersion 4",
  );
});

test("the builder builds a partial unique index", async () => {
  const { schema, sent } = window(IR_VERSION);

  await schema
    .table("users")
    .addIndex("uq_users_live_email", "email")
    .where("deleted_at IS NULL")
    .unique()
    .apply();

  assert.equal(
    JSON.stringify(sent[0]),
    '{"op":"add_index","table":"users","name":"uq_users_live_email","columns":["email"],' +
      '"where":"deleted_at IS NULL","unique":true}',
  );
});

test("the builder builds an expression index", async () => {
  const { schema, sent } = window(IR_VERSION);

  await schema
    .table("users")
    .addIndexOn("idx_users_lower_email", key("tenant_id"), expr("lower(email)"))
    .apply();

  assert.equal(
    JSON.stringify(sent[0]),
    '{"op":"add_index","table":"users","name":"idx_users_lower_email",' +
      '"keys":[{"column":"tenant_id"},{"expression":"lower(email)"}]}',
  );
});

test("a key of only columns is spelled columns, never keys", async () => {
  const { schema, sent } = window(IR_VERSION);

  await schema
    .table("users")
    .addIndexOn("idx_users_email", key("tenant_id"), key("email"))
    .apply();

  assert.equal(
    JSON.stringify(sent[0]),
    '{"op":"add_index","table":"users","name":"idx_users_email","columns":["tenant_id","email"]}',
  );
});

test("drop_index still accepts the columns spelling older migrations wrote", async () => {
  const { schema, sent } = window(IR_VERSION);

  await schema.table("users").dropIndex("idx_users_email").was(columns("email")).apply();

  assert.equal(
    JSON.stringify(sent[0]),
    '{"op":"drop_index","table":"users","name":"idx_users_email","from":{"columns":["email"]}}',
  );
});

test("drop_index records the whole definition", () => {
  assert.equal(
    encode({
      op: "drop_index",
      table: "users",
      name: "uq_users_live_email",
      from: { keys: [{ expression: "lower(email)" }], where: "deleted_at IS NULL", unique: true },
    }),
    '{"op":"drop_index","table":"users","name":"uq_users_live_email","from":' +
      '{"keys":[{"expression":"lower(email)"}],"where":"deleted_at IS NULL","unique":true}}',
  );
});

test("an index that names its key two ways, or blank, or lone-unique is refused", () => {
  assert.throws(
    () => check({ op: "add_index", table: "t", name: "i", columns: ["c"], unique: true }),
    /add_unique/,
  );
  assert.throws(
    () => check({ op: "add_index", table: "t", name: "i", keys: [{ column: "c" }] }),
    /key with an expression/,
  );
  assert.throws(
    () =>
      check({ op: "add_index", table: "t", name: "i", keys: [{ column: "c", expression: "x" }] }),
    /exactly one/,
  );
  assert.throws(
    () =>
      check({
        op: "add_index",
        table: "t",
        name: "i",
        keys: [{ column: " ", expression: "lower(c)" }],
      }),
    /exactly one/,
  );
  assert.throws(
    () => check({ op: "add_index", table: "t", name: "i", columns: ["c"], where: "   " }),
    /where is blank/,
  );
  assert.throws(
    () =>
      check({
        op: "add_index",
        table: "t",
        name: "i",
        columns: ["c"],
        keys: [{ expression: "lower(c)" }],
      }),
    /not both/,
  );
});

test("a blank where predicate is refused rather than emitted as a full index", async () => {
  const { schema, sent } = window(IR_VERSION);

  await assert.rejects(
    schema.table("users").addIndex("idx_users_live", "email").where("  ").apply(),
    /where is blank/,
  );
  assert.deepEqual(sent, []);
});

test("an extended index against an engine reading irVersion 3 is refused before it is sent", async () => {
  const { schema, sent } = window(3);

  await assert.rejects(
    schema.table("users").addIndex("i", "email").where("deleted_at IS NULL").apply(),
    /add_index carrying keys, where or unique, which needs irVersion 4, and the engine stated 3/,
  );
  assert.deepEqual(sent, []);
});
