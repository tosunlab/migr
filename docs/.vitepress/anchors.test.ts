import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { test } from "node:test";
import { missingAnchors } from "./anchors.ts";

// built writes a fake built site and returns its directory.
function built(t: { after: (fn: () => void) => void }, pages: Record<string, string>): string {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "anchors-"));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  for (const [file, html] of Object.entries(pages)) {
    fs.mkdirSync(path.dirname(path.join(dir, file)), { recursive: true });
    fs.writeFileSync(path.join(dir, file), html);
  }

  return dir;
}

test("a link to a heading the target page has resolves, in any of the forms the site writes", (t) => {
  const dir = built(t, {
    "ir.html": '<h2 id="7-the-operation-set">7.</h2><h3 id="create_table">c</h3><a href="#create_table">x</a>',
    "design/ir.html": '<a href="./../ir#7-the-operation-set">a</a><a href="/migr/ir.html#create_table">b</a>',
    "index.html": '<h2 id="caf&#233;">c</h2><a href="#caf%C3%A9">x</a><a href="https://example.com/#nowhere">y</a>',
  });

  assert.deepEqual(missingAnchors(dir, "/migr/"), []);
});

test("a link to a heading its page lacks is named, with the page it is on", (t) => {
  const dir = built(t, {
    "ir.html": '<h2 id="7-the-operation-set">7.</h2>',
    "design/ir.html": '<a href="./../ir#_7-the-operation-set">a</a><a href="./../gone#x">b</a>',
  });

  assert.deepEqual(missingAnchors(dir, "/migr/"), [
    "design/ir.html: ./../ir#_7-the-operation-set",
    "design/ir.html: ./../gone#x",
  ]);
});

test("a link off the site is judged only when the caller knows the page's headings", (t) => {
  const dir = built(t, {
    "index.html":
      '<a href="https://github.com/o/r/blob/main/README.md#installing">a</a>' +
      '<a href="https://github.com/o/r/blob/main/README.md#gone">b</a>' +
      '<a href="https://example.com/x#y">c</a>',
  });
  const readme = (url: URL) => (url.pathname.endsWith("README.md") ? new Set(["installing"]) : undefined);

  assert.deepEqual(missingAnchors(dir, "/migr/", readme), [
    "index.html: https://github.com/o/r/blob/main/README.md#gone",
  ]);
});
