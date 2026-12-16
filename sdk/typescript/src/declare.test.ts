import assert from "node:assert/strict";
import { PassThrough } from "node:stream";
import { test } from "node:test";

import { defineSchema, isSchemaDeclaration } from "./declare.ts";
import { Registry } from "./load.ts";
import { run } from "./session.ts";
import { t } from "./type.ts";
import type { Message } from "./wire/message.ts";
import { decode, encode, request, response } from "./wire/message.ts";

/** HANDSHAKE is what the engine offers, which this SDK answers with the one version it speaks. */
const HANDSHAKE = {
  protocolVersions: [1],
  irVersion: 1,
  client: { name: "migr", version: "0.1.0" },
  migrations: { dir: "/srv/app/schema", language: "typescript" },
  database: { name: "default", driver: "postgres" },
};

/** Session is one running session, and the two ends a test drives it from. */
interface Session {
  send(m: Message): void;
  take(): Promise<Message>;
  done: Promise<number>;
}

/** opened starts one session whose directory holds the given schema declarations. */
function opened(registry: Registry): Session {
  const input = new PassThrough();
  const held: Message[] = [];
  const waiting: ((m: Message) => void)[] = [];

  const done = run({
    input,
    load: async () => registry,
    send: async (line) => {
      const m = decode(line);
      const next = waiting.shift();

      if (next === undefined) {
        held.push(m);

        return;
      }

      next(m);
    },
  });

  return {
    send: (m) => {
      input.write(`${encode(m)}\n`);
    },
    take: () => {
      const first = held.shift();

      return first === undefined
        ? new Promise<Message>((resolve) => waiting.push(resolve))
        : Promise.resolve(first);
    },
    done,
  };
}

/** declaring builds a registry holding one declaration read from the given file. */
function declaring(...files: [string, Parameters<typeof defineSchema>[0]][]): Registry {
  const registry = new Registry();

  for (const [file, declare] of files) {
    registry.declare(file, defineSchema(declare));
  }

  return registry;
}

/** handshaken opens a session and completes the handshake, which every method needs first. */
async function handshaken(registry: Registry): Promise<Session> {
  const session = opened(registry);

  session.send(request(1, "initialize", HANDSHAKE));

  const answer = await session.take();

  assert.equal(answer.error, undefined, `the handshake failed: ${JSON.stringify(answer.error)}`);

  return session;
}

test("defineSchema brands its result, which isSchemaDeclaration recognises and a bare value is not", () => {
  const declaration = defineSchema(async () => undefined);

  assert.ok(isSchemaDeclaration(declaration));
  assert.ok(!isSchemaDeclaration({ declare: async () => undefined }));
  assert.ok(!isSchemaDeclaration(undefined));
});

test("schema.declare emits every declaration through the callback and reports the count", async () => {
  const session = await handshaken(
    declaring(
      [
        "accounts.ts",
        async (s) => {
          await s.createTable("accounts").column("id", t.uuid()).primaryKey("id").apply();
        },
      ],
      [
        "members.ts",
        async (s) => {
          await s.createTable("members").column("id", t.uuid()).primaryKey("id").apply();
        },
      ],
    ),
  );

  session.send(request(2, "schema.declare", {}));

  let applied = 0;

  for (;;) {
    const m = await session.take();

    if (m.method === "host.schema.apply") {
      applied += 1;
      session.send(response(m.id as number, { recorded: 1 }));

      continue;
    }

    assert.deepEqual(m.result, { operations: 2 });
    assert.equal(applied, 2);

    break;
  }

  session.send(request(99, "shutdown", {}));
  await session.take();
  await session.done;
});

test("schema.declare over a directory of no declarations emits nothing", async () => {
  const session = await handshaken(new Registry());

  session.send(request(2, "schema.declare", {}));

  const answer = await session.take();

  assert.deepEqual(answer.result, { operations: 0 });

  session.send(request(99, "shutdown", {}));
  await session.take();
  await session.done;
});

test("a declaration that throws is reported as migration_failed", async () => {
  const session = await handshaken(
    declaring([
      "boom.ts",
      async () => {
        throw new Error("this declaration would not run");
      },
    ]),
  );

  session.send(request(2, "schema.declare", {}));

  const answer = await session.take();

  assert.ok(answer.error);
  assert.equal((answer.error.data as Record<string, unknown>)["slug"], "migration_failed");

  session.send(request(99, "shutdown", {}));
  await session.take();
  await session.done;
});
