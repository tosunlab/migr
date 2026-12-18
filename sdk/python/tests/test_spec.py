"""The third copy of the IR, held to the document rather than to either of the other two.

Decoding is the half that matters. Every checked vector is read into this copy's shapes, which refuse
a member they do not define, and then re-encoded byte for byte. Member order, omitted optionals,
escaping, and type spelling all have to match exactly, because docs/ir.md §4.2 makes those bytes a
compatibility surface. Ported from sdk/typescript/src/spec.test.ts.
"""

from __future__ import annotations

import json
import re
import unittest
from dataclasses import dataclass, field
from pathlib import Path
from typing import List, Optional

from migr.check import check
from migr.column import ACTIONS, FUNCTIONS
from migr.kind import is_kind, kinds
from migr.operation import SHAPES, STRUCTURES, decode, encode
from migr.type import TYPE_KINDS

_SPEC_PATH = Path(__file__).resolve().parents[3] / "docs" / "ir.md"


@dataclass
class Example:
    """Example is one checked JSON block, with the line it starts on for failure messages."""

    line: int
    body: str


@dataclass
class Field:
    """Field is one row of an operation's field table."""

    name: str
    required: bool
    line: int


@dataclass
class Section:
    """Section is one operation's entry in the specification."""

    kind: str
    line: int
    examples: List[Example] = field(default_factory=list)
    fields: List[Field] = field(default_factory=list)


def _lines() -> List[str]:
    """_lines reads the specification, refusing to skip when it is missing."""
    return _SPEC_PATH.read_text(encoding="utf8").replace("\r\n", "\n").split("\n")


def _fence_tag(line: str) -> Optional[str]:
    """_fence_tag reports a fenced block's language tag when a line opens or closes a fence."""
    return line[3:].strip() if line.startswith("```") else None


def _operation_heading(line: str) -> Optional[str]:
    """_operation_heading reports the operation a level-three heading names, when it names one."""
    return _backticked(line[4:].strip()) if line.startswith("### ") else None


def _cells_of(line: str) -> List[str]:
    """_cells_of splits one markdown table row into its cells."""
    trimmed = line.strip()

    if not trimmed.startswith("|"):
        return []

    if trimmed.startswith("|"):
        trimmed = trimmed[1:]

    if trimmed.endswith("|"):
        trimmed = trimmed[:-1]

    return [cell.strip() for cell in trimmed.split("|")]


def _field_rows(line: str, number: int) -> List[Field]:
    """_field_rows reports the members a field table row names, one row standing for several."""
    cells = _cells_of(line)
    required = cells[2].replace("*", "").strip() if len(cells) > 2 else None

    if required != "yes" and required != "no" and not (required is not None and required.startswith("one of")):
        return []

    source = cells[0] if cells else ""

    return [Field(name=name, required=required == "yes", line=number) for name in _all_backticked(source)]


def _backticked(text: str) -> Optional[str]:
    """_backticked unwraps the first value written between backticks, with or without a link label."""
    written = re.match(r"^\[?`([^`]+)`", text)

    return written.group(1) if written else None


def _all_backticked(line: str) -> List[str]:
    """_all_backticked unwraps every value written between backticks on one line."""
    return re.findall(r"`([^`]+)`", line)


def _sections() -> List[Section]:
    """_sections walks the document, collecting each operation heading and what is under it."""
    found: List[Section] = []
    current: Optional[Section] = None
    fence: Optional[str] = None
    block: List[str] = []
    opened = 0

    for at, line in enumerate(_lines()):
        number = at + 1
        tag = _fence_tag(line)

        if tag is not None:
            if fence is None:
                fence = tag
                opened = number
                block = []
            else:
                if current is not None and fence == "json":
                    current.examples.append(Example(line=opened, body="\n".join(block)))

                fence = None

            continue

        if fence is not None:
            block.append(line)

            continue

        heading = _operation_heading(line)

        if heading is not None:
            current = Section(kind=heading, line=number)
            found.append(current)

            continue

        if line.startswith("## "):
            current = None

            continue

        rows = _field_rows(line, number)

        if rows and current is not None:
            current.fields.extend(rows)

    assert fence is None, f"{_SPEC_PATH}: a fenced block opened at line {opened} never closes"

    return found


def _run_after(marker: str) -> List[str]:
    """_run_after returns the first unbroken run of non-empty lines following a marker line."""
    all_lines = _lines()
    at = next((i for i, line in enumerate(all_lines) if line.strip().startswith(marker)), -1)

    assert at >= 0, f"{_SPEC_PATH} no longer carries {json.dumps(marker)}"

    at += 1
    while at < len(all_lines) and all_lines[at].strip() == "":
        at += 1

    start = at

    while at < len(all_lines) and all_lines[at].strip() != "":
        at += 1

    return all_lines[start:at]


def _compact(body: str) -> str:
    """_compact strips the whitespace an example is pretty-printed with, leaving its bytes otherwise."""
    inside = False
    escaped = False
    built = ""

    for character in body:
        if inside:
            built += character
            escaped = not escaped and character == "\\"
            inside = escaped or character != '"'

            continue

        if character == '"':
            inside = True
            built += character

            continue

        if character not in " \t\n\r":
            built += character

    return built


class SpecTest(unittest.TestCase):
    """SpecTest holds this SDK's codec to every vector docs/ir.md carries."""

    def test_documents_every_operation_and_no_others(self) -> None:
        documented: dict[str, int] = {}

        for section in _sections():
            first = documented.get(section.kind)
            self.assertIsNone(
                first,
                f"{_SPEC_PATH}:{section.line}: {section.kind} is documented twice, also at line {first}",
            )
            documented[section.kind] = section.line
            self.assertTrue(
                is_kind(section.kind),
                f"{_SPEC_PATH}:{section.line}: a section names {section.kind}, which this SDK cannot emit",
            )

        for kind in kinds():
            self.assertIn(kind, documented, f"{kind} has no section in {_SPEC_PATH}")

    def test_every_example_round_trips_byte_for_byte(self) -> None:
        checked = 0

        for section in _sections():
            self.assertGreater(
                len(section.examples), 0, f"{_SPEC_PATH}:{section.line}: no checked example"
            )

            for example in section.examples:
                where = f"{_SPEC_PATH}:{example.line}"
                op = decode(json.loads(example.body))
                self.assertEqual(
                    op.op, section.kind, f"{where}: an example under {section.kind} decoded as {op.op}"
                )
                check(op)
                self.assertEqual(
                    encode(op),
                    _compact(example.body),
                    f"{where}: the example is not the document this SDK emits",
                )
                checked += 1

        self.assertGreaterEqual(checked, len(kinds()), f"only {checked} vectors were checked")

    def test_undeclared_member_is_refused_not_skipped(self) -> None:
        with self.assertRaisesRegex(Exception, '"descending"'):
            decode(
                {
                    "op": "add_index",
                    "table": "users",
                    "name": "i",
                    "columns": ["email"],
                    "descending": True,
                }
            )

    def test_field_tables_are_the_members_this_copy_declares(self) -> None:
        for section in _sections():
            self.assertTrue(is_kind(section.kind))
            self.assertGreater(
                len(section.fields), 0, f"{_SPEC_PATH}:{section.line}: {section.kind} tabulates no fields"
            )
            self._assert_shape_matches(section.kind, SHAPES[section.kind], section.fields)

    def test_shared_column_structure(self) -> None:
        documented: List[Field] = []
        for at, line in enumerate(_run_after("### 6.1 Column")):
            documented.extend(_field_rows(line, at))

        self.assertGreater(len(documented), 0, f"{_SPEC_PATH} §6.1 tabulates no fields")
        self._assert_shape_matches("Column", STRUCTURES["COLUMN"], documented)

    def test_logical_type_vocabulary(self) -> None:
        standalone: List[str] = []
        for line in _run_after("Fourteen stand alone:"):
            standalone.extend(_all_backticked(line))

        parameterized: List[str] = []
        for line in _run_after("Four take parameters:"):
            form = _backticked(_cells_of(line)[0] if _cells_of(line) else "")
            if form is not None:
                parameterized.append(form.split("(")[0])

        self.assertEqual(
            sorted(standalone + parameterized),
            sorted(TYPE_KINDS),
            "the logical types documented and the ones this SDK spells are not one set",
        )

    def test_the_two_closed_sets(self) -> None:
        functions: List[str] = []
        for line in _run_after("### 6.3 Default functions"):
            functions.extend(_all_backticked(line))
        self.assertEqual(sorted(functions), sorted(FUNCTIONS))

        actions: List[str] = []
        for line in _run_after("### 6.4 Referential actions"):
            actions.extend(_all_backticked(line))
        self.assertEqual(sorted(actions), sorted(ACTIONS))

    def _assert_shape_matches(self, subject: str, shape, documented: List[Field]) -> None:
        """_assert_shape_matches reports whether a shape declares exactly what one table tabulates."""
        declared = {member.name: member for member in shape}

        for field_row in documented:
            member = declared.get(field_row.name)
            self.assertIsNotNone(
                member,
                f"{_SPEC_PATH}:{field_row.line}: {subject} documents {field_row.name}, undeclared here",
            )
            self.assertEqual(
                member.required,
                field_row.required,
                f"{_SPEC_PATH}:{field_row.line}: {subject}.{field_row.name} is documented required={field_row.required}",
            )
            del declared[field_row.name]

        self.assertEqual(
            list(declared.keys()),
            [],
            f"this SDK declares members on {subject} that the document tabulates nowhere",
        )


if __name__ == "__main__":
    unittest.main()
