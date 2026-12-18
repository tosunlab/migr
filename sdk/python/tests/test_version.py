"""Ported from sdk/typescript/src/version.test.ts, adapted to the Python distribution."""

from __future__ import annotations

import platform
import re
import unittest
from pathlib import Path

from migr.version import (
    IR_VERSION,
    LANGUAGE,
    PROTOCOL_VERSION,
    PROTOCOL_VERSIONS,
    SDK_NAME,
    VERSION,
    language_runtime,
)

_PROTOCOL_PATH = Path(__file__).resolve().parents[3] / "docs" / "protocol.md"


def _specified_protocol_version() -> int:
    """_specified_protocol_version reads the protocol version the specification states in its title."""
    spec = _PROTOCOL_PATH.read_text(encoding="utf8")
    stated = re.search(r"^#\s+migr Runtime Protocol.*`protocolVersion`\s+(\d+)", spec, re.MULTILINE)

    assert stated, "docs/protocol.md does not state a protocolVersion in its title"

    return int(stated.group(1))


def _major(version: str) -> int:
    """_major returns the major of a version, ignoring any prerelease or build suffix."""
    parsed = re.match(r"^(\d+)\.", version)

    assert parsed, f"{version} does not begin with a major version"

    return int(parsed.group(1))


class VersionTest(unittest.TestCase):
    """VersionTest holds the handshake constants to the specification and the distribution."""

    def test_sdk_name(self) -> None:
        self.assertEqual(SDK_NAME, "migr")

    def test_major_is_the_protocol_version(self) -> None:
        self.assertEqual(
            _major(VERSION),
            PROTOCOL_VERSION,
            "migr encodes the protocol version in its major: 1.x speaks protocol 1",
        )

    def test_protocol_version_is_the_one_the_specification_states(self) -> None:
        self.assertEqual(
            PROTOCOL_VERSION,
            _specified_protocol_version(),
            "docs/protocol.md is normative, and this SDK is held to it rather than to the Go engine",
        )

    def test_versions_offered_at_initialize_include_the_one_spoken(self) -> None:
        self.assertIn(PROTOCOL_VERSION, PROTOCOL_VERSIONS)
        self.assertEqual(sorted(PROTOCOL_VERSIONS), list(PROTOCOL_VERSIONS))

    def test_ir_version_is_stated_rather_than_negotiated(self) -> None:
        self.assertIsInstance(IR_VERSION, int)
        self.assertGreaterEqual(IR_VERSION, 1)

    def test_language_is_spelled_as_migr_yaml_spells_it(self) -> None:
        self.assertEqual(LANGUAGE, "python")

    def test_language_runtime_is_the_python_executing_this_migration(self) -> None:
        self.assertEqual(language_runtime(), platform.python_version())


if __name__ == "__main__":
    unittest.main()
