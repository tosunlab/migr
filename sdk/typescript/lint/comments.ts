// The repository's two comment rules, for TypeScript and JavaScript: no comment inside a function
// body, and a doc comment is one line. internal/lint holds Go to them; this holds the SDK and
// npm/cli, which make lint runs it over. CLAUDE.md §9 has the reasoning: a block that needs a comment
// should be a named function, whose name every call site shows, and longer prose belongs in a file's
// header block or in docs/.
//
// A doc comment is the run of comments directly above a declaration, with no blank line between, as
// it is for Go. A block separated from what follows by a blank line is prose rather than a doc
// comment, and a file's header is one. Comments a tool reads rather than a person -- @ts-expect-error
// with its reason, prettier-ignore -- are exempt, as //go: and //nolint: are in Go.
//
// Comments are collected from the parse tree's tokens, never by scanning the text, which would read
// a regular expression or a template literal holding "//" as a comment.

import { readdirSync, readFileSync } from "node:fs";
import { join, relative } from "node:path";
import ts from "typescript";

/** Finding is one comment-rule violation, located in a source file. */
export interface Finding {
  /** path is the file, as given to the check. */
  path: string;
  /** line is where the comment starts, counting from one. */
  line: number;
  /** column is where on that line it starts, counting from one. */
  column: number;
  /** message says which rule it breaks and what to do instead. */
  message: string;
}

/** inBody is the message for a comment inside a function body. */
export const inBody =
  "comment inside a function body; extract the block into a named function so the name carries the explanation";

/** longDoc is the message for a doc comment running past one line. */
export const longDoc =
  "doc comment must be a single line; move longer prose into the file's header block or docs/";

/** exempt are the comment forms that instruct a tool rather than explain code. */
const exempt = ["// @ts-expect-error", "// prettier-ignore"];

/** sources are the file extensions the check reads. */
const sources = [".ts", ".mts", ".cts", ".js", ".mjs", ".cjs"];

/** skipped are the directories that hold no source of this repository's own. */
const skipped: Record<string, true> = { node_modules: true, dist: true, testdata: true };

/** checkSource reports the comment-rule violations in one file's text. */
export function checkSource(path: string, text: string): Finding[] {
  const kind = /\.[mc]?ts$/.test(path) ? ts.ScriptKind.TS : ts.ScriptKind.JS;
  const file = ts.createSourceFile(path, text, ts.ScriptTarget.Latest, true, kind);
  const comments = commentsOf(file);
  const bodies = bodiesOf(file);

  const found = [
    ...comments
      .filter((c) => !isExempt(file, c) && bodies.some((b) => c.pos > b.pos && c.pos < b.end))
      .map((c) => finding(file, c.pos, inBody)),
    ...longDocs(file).map((pos) => finding(file, pos, longDoc)),
  ];

  return found.sort((a, b) => a.line - b.line || a.column - b.column);
}

/** check walks every given root and reports the violations in each source file below it. */
export function check(roots: string[]): Finding[] {
  return roots.flatMap((root) =>
    filesBelow(root).flatMap((path) => checkSource(path, readFileSync(path, "utf8"))),
  );
}

/** filesBelow lists every source file under a root, skipping dependencies, builds and dot-directories. */
function filesBelow(root: string): string[] {
  return readdirSync(root, { withFileTypes: true, recursive: true })
    .filter((entry) => entry.isFile() && sources.some((ext) => entry.name.endsWith(ext)))
    .map((entry) => join(entry.parentPath, entry.name))
    .filter(
      (path) =>
        !relative(root, path)
          .split(/[\\/]/)
          .some((segment) => skipped[segment] || segment.startsWith(".")),
    )
    .sort();
}

/** commentsOf collects every comment in a file once, from the trivia around each of its tokens. */
function commentsOf(file: ts.SourceFile): ts.CommentRange[] {
  const text = file.getFullText();
  const seen = new Map<number, ts.CommentRange>();

  const collect = (ranges: ts.CommentRange[] | undefined): void => {
    for (const range of ranges ?? []) {
      seen.set(range.pos, range);
    }
  };

  const visit = (node: ts.Node): void => {
    collect(ts.getLeadingCommentRanges(text, node.getFullStart()));
    collect(ts.getTrailingCommentRanges(text, node.getEnd()));
    node
      .getChildren(file)
      .filter((child) => !ts.isJSDoc(child))
      .forEach(visit);
  };

  visit(file);

  return [...seen.values()];
}

/** bodiesOf returns the brace-to-brace range of every function body in a file. */
function bodiesOf(file: ts.SourceFile): ts.TextRange[] {
  const bodies: ts.TextRange[] = [];

  const visit = (node: ts.Node): void => {
    if (ts.isFunctionLike(node) && "body" in node && node.body && ts.isBlock(node.body)) {
      bodies.push({ pos: node.body.getStart(file), end: node.body.getEnd() - 1 });
    }

    ts.forEachChild(node, visit);
  };

  visit(file);

  return bodies;
}

/** isExempt reports a comment that instructs a tool rather than explains code. */
function isExempt(file: ts.SourceFile, comment: ts.CommentRange): boolean {
  const text = file.getFullText().slice(comment.pos, comment.end);

  return exempt.some((prefix) => text.startsWith(prefix));
}

/** longDocs returns where each doc comment running past one line starts. */
function longDocs(file: ts.SourceFile): number[] {
  const starts: number[] = [];

  const visit = (node: ts.Node): void => {
    const doc = docOf(file, node);
    if (doc.length > 0 && significantLines(file, doc) > 1) {
      starts.push(doc[0]!.pos);
    }

    ts.forEachChild(node, visit);
  };

  ts.forEachChild(file, visit);

  return starts;
}

/** docOf returns the comments directly above a declaration, with no blank line between them or below them. */
function docOf(file: ts.SourceFile, node: ts.Node): ts.CommentRange[] {
  if (!isDeclaration(node)) {
    return [];
  }

  const ranges = ts.getLeadingCommentRanges(file.getFullText(), node.getFullStart()) ?? [];
  const doc: ts.CommentRange[] = [];
  let below = lineOf(file, node.getStart(file));

  for (const range of [...ranges].reverse()) {
    if (lineOf(file, range.end) !== below - 1) {
      break;
    }

    doc.unshift(range);
    below = lineOf(file, range.pos);
  }

  return doc;
}

/** isDeclaration reports a node a doc comment documents: a function, class, type, member or variable. */
function isDeclaration(node: ts.Node): boolean {
  return (
    ts.isFunctionDeclaration(node) ||
    ts.isClassDeclaration(node) ||
    ts.isInterfaceDeclaration(node) ||
    ts.isTypeAliasDeclaration(node) ||
    ts.isEnumDeclaration(node) ||
    ts.isEnumMember(node) ||
    ts.isVariableStatement(node) ||
    ts.isPropertyDeclaration(node) ||
    ts.isPropertySignature(node) ||
    ts.isMethodDeclaration(node) ||
    ts.isMethodSignature(node) ||
    ts.isConstructorDeclaration(node) ||
    ts.isGetAccessorDeclaration(node) ||
    ts.isSetAccessorDeclaration(node)
  );
}

/** significantLines counts the lines a doc comment spans, leaving out the ones that instruct a tool. */
function significantLines(file: ts.SourceFile, doc: ts.CommentRange[]): number {
  return doc
    .filter((range) => !isExempt(file, range))
    .reduce((lines, range) => lines + lineOf(file, range.end) - lineOf(file, range.pos) + 1, 0);
}

/** lineOf returns the zero-based line a position is on. */
function lineOf(file: ts.SourceFile, pos: number): number {
  return file.getLineAndCharacterOfPosition(pos).line;
}

/** finding locates one violation, counting lines and columns from one. */
function finding(file: ts.SourceFile, pos: number, message: string): Finding {
  const { line, character } = file.getLineAndCharacterOfPosition(pos);

  return { path: file.fileName, line: line + 1, column: character + 1, message };
}

/** main checks the roots it is given, printing each violation, and exits 1 where there are any. */
function main(roots: string[]): void {
  const found = check(roots.length > 0 ? roots : ["."]);

  for (const f of found) {
    process.stderr.write(`${f.path}:${f.line}:${f.column}: ${f.message}\n`);
  }

  if (found.length > 0) {
    process.stderr.write(`commentlint: ${found.length} violation(s)\n`);
    process.exitCode = 1;
  }
}

if (import.meta.main) {
  main(process.argv.slice(2));
}
