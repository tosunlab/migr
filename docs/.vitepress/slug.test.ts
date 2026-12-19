import assert from "node:assert/strict";
import { test } from "node:test";
import { slugify } from "./slug.ts";

// Each expected slug is the id GitHub gives that heading in these docs.
const github: [string, string][] = [
  ["7. The operation set", "7-the-operation-set"],
  ["10.2 What is a breaking change", "102-what-is-a-breaking-change"],
  ["migr Driver Plugin Protocol — protocolVersion 1", "migr-driver-plugin-protocol--protocolversion-1"],
  ["4. Host → plugin: the driver", "4-host--plugin-the-driver"],
  ["Scratcher.ScratchDSN, ChunkCompiler.CompileChunk", "scratcherscratchdsn-chunkcompilercompilechunk"],
  ["The shadow-table methods (Shadower)", "the-shadow-table-methods-shadower"],
  ["create_table", "create_table"],
  ["What the catalog can't say", "what-the-catalog-cant-say"],
  ["$/cancel", "cancel"],
];

test("a heading's slug is the one GitHub gives it", () => {
  for (const [heading, slug] of github) {
    assert.equal(slugify(heading), slug, heading);
  }
});
