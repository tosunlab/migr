"""The second copy of the wire, held to the document rather than to the first.

docs/protocol.md is normative, and its checked examples are byte-exact round-trip vectors: every one
of them decodes into this copy's envelope and re-encodes to the same bytes. That is what catches an
implementation written from the other side's code rather than from the document -- member order and
spelling are specified here rather than incidental. The count is read from the document rather than
written down, so a new example is covered on the day it is added.
"""

import json
import pathlib
import re
import unittest

from migr.wire.code import CODES, slug_of
from migr.wire.message import JSONRPC, decode, encode
from migr.wire.method import METHODS, PROTOCOL_VERSION
from migr.wire.payload import DIRECTIONS, LEVELS, MODES

_SPEC = pathlib.Path(__file__).resolve().parents[3] / "docs" / "protocol.md"


def _lines() -> list[str]:
    """_lines reads the specification, refusing to skip when it is missing."""
    return _SPEC.read_text(encoding="utf-8").replace("\r\n", "\n").split("\n")


def _checked() -> list[tuple[int, str]]:
    """_checked collects every checked JSON block in the document, in the order it carries them."""
    found: list[tuple[int, str]] = []
    fence: str | None = None
    block: list[str] = []
    opened = 0

    for at, line in enumerate(_lines()):
        if not line.startswith("```"):
            if fence is not None:
                block.append(line)
            continue

        if fence is None:
            fence = line[3:].strip()
            block = []
            opened = at + 1
            continue

        if fence == "json":
            found.append((opened, "\n".join(block)))

        fence = None

    assert fence is None, f"{_SPEC}: a fenced block opened at line {opened} never closes"

    return found


def _methods() -> list[str]:
    """_methods collects the level-three headings that name a method and nothing else."""
    out: list[str] = []

    for line in _lines():
        if line.startswith("### "):
            named = _backticked(line[4:].strip())
            if named is not None:
                out.append(named)

    return out


def _tabulated() -> dict[int, str]:
    """_tabulated collects the number and slug every code table row assigns."""
    found: dict[int, str] = {}

    for line in _lines():
        cells = _cells_of(line)

        if len(cells) < 3:
            continue

        number = _backticked(cells[0])
        slug = _backticked(cells[1])

        if number is None or slug is None:
            continue

        try:
            found[int(number)] = slug
        except ValueError:
            continue

    return found


def _cells_of(line: str) -> list[str]:
    """_cells_of splits one markdown table row into its cells, and reports none for any other line."""
    trimmed = line.strip()

    if not trimmed.startswith("|") or not trimmed.endswith("|"):
        return []

    return [cell.strip() for cell in trimmed[1:-1].split("|")]


def _backticked(text: str) -> str | None:
    """_backticked reads the one backticked value a cell or heading holds, and nothing else."""
    written = re.fullmatch(r"`([^`]+)`", text)

    return written.group(1) if written else None


def _values_for(member: str) -> list[str]:
    """_values_for collects the values a parameter table's row offers for one member."""
    for line in _lines():
        cells = _cells_of(line)

        if cells and _backticked(cells[0]) == member:
            return _quoted(cells[1] if len(cells) > 1 else "")

    raise AssertionError(f"{_SPEC} tabulates no row for {member!r}")


def _quoted(cell: str) -> list[str]:
    """_quoted collects every backticked, double-quoted value one cell offers."""
    return re.findall(r'`"([^"]+)"`', cell)


def _stated_after(marker: str) -> list[str]:
    """_stated_after collects every backticked name on the line that opens with a marker."""
    line = next((one for one in _lines() if one.startswith(marker)), None)

    assert line is not None, f"{_SPEC} no longer carries a line opening {marker!r}"

    stated = line.split(", and ")[0]

    return re.findall(r"`([^`]+)`", stated)[1:]


class ProtocolTest(unittest.TestCase):
    def test_every_method_documented(self) -> None:
        documented = _methods()

        self.assertTrue(documented, f"{_SPEC} documents no method at all")
        self.assertEqual(sorted(documented), sorted(METHODS))

    def test_every_code_and_slug(self) -> None:
        stated = _tabulated()

        self.assertTrue(stated, f"{_SPEC} tabulates no error code at all")

        for code, slug in stated.items():
            self.assertEqual(slug_of(code), slug)

        for code in CODES:
            self.assertIn(code, stated)

    def test_every_checked_block_round_trips(self) -> None:
        found = _checked()

        self.assertTrue(found, f"{_SPEC} carries no checked example at all")

        for line, body in found:
            self.assertEqual(
                encode(decode(body)),
                body,
                f"{_SPEC}:{line}: the example re-encodes differently, and member order is specified here",
            )

    def test_every_checked_block_is_a_message(self) -> None:
        for line, body in _checked():
            parsed = json.loads(body)

            self.assertIsInstance(parsed, dict)
            self.assertEqual(parsed["jsonrpc"], JSONRPC, f"{_SPEC}:{line}")

    def test_protocol_version_described(self) -> None:
        want = f"### 10.1 What `protocolVersion` {PROTOCOL_VERSION} covers"

        self.assertIn(want, _lines())

    def test_three_closed_sets(self) -> None:
        self.assertEqual(sorted(_values_for("direction")), sorted(DIRECTIONS))
        self.assertEqual(sorted(_values_for("mode")), sorted(MODES))
        self.assertEqual(sorted(_stated_after("`level` is ")), sorted(LEVELS))


if __name__ == "__main__":
    unittest.main()
