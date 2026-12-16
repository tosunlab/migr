import assert from "node:assert/strict";
import { test } from "node:test";

import { checkSource, inBody, longDoc } from "./comments.ts";

/** flagged renders what the check finds in one source as line:message pairs. */
function flagged(source: string, path = "fixture.ts"): string[] {
  return checkSource(path, source).map(
    (f) => `${f.line}:${f.message === inBody ? "in-body" : "long-doc"}`,
  );
}

test("a comment inside any kind of function body is a violation", () => {
  const source = `/** f is a function. */
function f() {
  // in a declaration
  return 1;
}

/** g is an arrow. */
const g = () => {
  return 2; // trailing a statement
};

/** C is a class. */
class C {
  /** c constructs one. */
  constructor() {
    // in a constructor
  }

  /** m is a method. */
  m() {
    const o = {
      inner() {
        /* in an object literal's method */
      },
    };
    return function () {
      // in a function expression
      return o;
    };
  }

  /** v is a getter. */
  get v() {
    return 3;
    // before the closing brace, after the last statement
  }
}
`;

  assert.deepEqual(flagged(source), [
    "3:in-body",
    "9:in-body",
    "16:in-body",
    "23:in-body",
    "27:in-body",
    "35:in-body",
  ]);
});

test("directives a tool reads may sit in a body, and text that only looks like a comment is not one", () => {
  const source = `/** f is a function. */
function f(): string {
  // @ts-expect-error a number is not a string, which is what this asserts
  const n: string = 1;
  // prettier-ignore
  const grid = [1,0,
                0,1];
  const pattern = /\\/\\/ not a comment/;
  const text = \`// not a comment either \${n}\`;
  return String(grid) + pattern.source + text;
}
`;

  assert.deepEqual(flagged(source), []);
});

test("a doc comment longer than one line is a violation, however it is spelled", () => {
  const source = `/**
 * f is a function.
 */
function f() {}

// g is a constant
// described over two lines.
const g = 1;

/** I is an interface. */
interface I {
  /** a is one line. */
  a: string;
  /** b runs
   * onto a second. */
  b: string;
}
`;

  assert.deepEqual(flagged(source), ["1:long-doc", "6:long-doc", "14:long-doc"]);
});

test("prose a blank line separates from a declaration is not its doc comment, and a header is not either", () => {
  const source = `// A file's header runs as long as it needs to.
//
// It is the package doc of a TypeScript file.

import { join } from "node:path";

// Longer prose about what follows sits above the one-line doc,
// a blank line between them.

/** f joins two paths. */
export function f(a: string, b: string): string {
  return join(a, b);
}
`;

  assert.deepEqual(flagged(source), []);
});

test("JavaScript is held to the same rules", () => {
  const source = `"use strict";

// locate finds the binary
// and says where.
function locate() {
  // explained inline
  return 1;
}
`;

  assert.deepEqual(flagged(source, "bin/migr.js"), ["3:long-doc", "6:in-body"]);
});
