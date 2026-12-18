"""The repository's two comment rules, for Python: no comment inside a function body, and a doc
string on a declaration is one line.

internal/lint holds Go to them and sdk/typescript/lint holds the TypeScript SDK; this holds the
Python SDK, which make lint runs it over. CLAUDE.md §9 has the reasoning: a block that needs a comment
should be a named function, whose name every call site shows, and longer prose belongs in a module's
header docstring or in docs/. A module docstring is that header and is exempt from the one-line rule.
Comments a tool reads rather than a person -- type, noqa, pragma and the like -- are exempt, as //go:
and //nolint: are in Go. Comments are read from the token stream, never by scanning the text, so a
"#" inside a string is not mistaken for one.
"""

from __future__ import annotations

import ast
import io
import os
import sys
import tokenize
from dataclasses import dataclass

IN_BODY = (
    "comment inside a function body; extract the block into a named function so the name carries "
    "the explanation"
)
"""IN_BODY is the message for a comment inside a function body."""

LONG_DOC = (
    "docstring must be a single line; move longer prose into the module's header docstring or docs/"
)
"""LONG_DOC is the message for a declaration docstring running past one line."""

_EXEMPT = (
    "type:",
    "noqa",
    "pragma:",
    "pylint:",
    "mypy:",
    "nosec",
    "isort:",
    "fmt:",
    "yapf:",
    "!",
    "-*-",
)
"""_EXEMPT are the comment forms that instruct a tool rather than explain code."""

_SKIPPED = ("__pycache__",)
"""_SKIPPED are the directories that hold no source of this repository's own."""


@dataclass(frozen=True)
class Finding:
    """Finding is one comment-rule violation, located in a source file."""

    path: str
    line: int
    column: int
    message: str


def check_source(path: str, text: str) -> list[Finding]:
    """check_source reports the comment-rule violations in one file's text."""
    tree = ast.parse(text)
    bodies = _body_spans(tree)
    found: list[Finding] = []
    found.extend(_in_body(path, text, bodies))
    found.extend(_long_docs(path, tree))
    return sorted(found, key=lambda f: (f.line, f.column))


def check(roots: list[str]) -> list[Finding]:
    """check walks every given root and reports the violations in each source file below it."""
    found: list[Finding] = []
    for root in roots:
        for path in _files_below(root):
            with open(path, encoding="utf-8") as handle:
                found.extend(check_source(path, handle.read()))
    return found


def _files_below(root: str) -> list[str]:
    """_files_below lists every Python file under a root, skipping caches and dot-directories."""
    if os.path.isfile(root):
        return [root]
    paths: list[str] = []
    for current, directories, files in os.walk(root):
        directories[:] = [
            d for d in directories if d not in _SKIPPED and not d.startswith(".")
        ]
        paths.extend(os.path.join(current, name) for name in files if name.endswith(".py"))
    return sorted(paths)


def _body_spans(tree: ast.AST) -> list[tuple[int, int]]:
    """_body_spans returns the line range below each function's signature, where its body lives."""
    spans: list[tuple[int, int]] = []
    for node in ast.walk(tree):
        if isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef)) and node.body:
            spans.append((_header_last(node) + 1, node.end_lineno or node.body[0].lineno))
    return spans


def _header_last(node: ast.AST) -> int:
    """_header_last returns the last line of a function's signature, above which its body begins."""
    last = node.lineno
    for child in ast.walk(node.args):
        last = max(last, getattr(child, "end_lineno", None) or last)
    if node.returns is not None:
        last = max(last, node.returns.end_lineno or last)
    return last


def _in_body(path: str, text: str, bodies: list[tuple[int, int]]) -> list[Finding]:
    """_in_body reports every non-exempt comment whose line falls inside a function body."""
    found: list[Finding] = []
    for token in tokenize.generate_tokens(io.StringIO(text).readline):
        if token.type != tokenize.COMMENT or _is_exempt(token.string):
            continue
        line = token.start[0]
        if any(start <= line <= end for start, end in bodies):
            found.append(Finding(path, line, token.start[1] + 1, IN_BODY))
    return found


def _long_docs(path: str, tree: ast.AST) -> list[Finding]:
    """_long_docs reports every declaration whose docstring runs past a single line."""
    found: list[Finding] = []
    for node in ast.walk(tree):
        if not isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef, ast.ClassDef)):
            continue
        doc = _docstring(node)
        if doc is not None and (doc.end_lineno or doc.lineno) > doc.lineno:
            found.append(Finding(path, doc.lineno, doc.col_offset + 1, LONG_DOC))
    return found


def _docstring(node: ast.AST) -> ast.Constant | None:
    """_docstring returns the string expression a declaration opens with, if it opens with one."""
    body = getattr(node, "body", [])
    if not body or not isinstance(body[0], ast.Expr):
        return None
    value = body[0].value
    if isinstance(value, ast.Constant) and isinstance(value.value, str):
        return value
    return None


def _is_exempt(comment: str) -> bool:
    """_is_exempt reports a comment that instructs a tool rather than explains code."""
    body = comment.lstrip("#").strip()
    return any(body.startswith(prefix) for prefix in _EXEMPT)


def main(roots: list[str]) -> int:
    """main checks the roots it is given, printing each violation, and returns 1 where there are any."""
    found = check(roots or ["."])
    for finding in found:
        sys.stderr.write(f"{finding.path}:{finding.line}:{finding.column}: {finding.message}\n")
    if found:
        sys.stderr.write(f"commentlint: {len(found)} violation(s)\n")
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
