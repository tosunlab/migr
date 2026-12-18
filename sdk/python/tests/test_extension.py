"""The chain builds the extension operations irVersion 4 added, and records a drop's prior version."""

from __future__ import annotations

import unittest

from migr.operation import encode

from .support import RecordingSchema


class ExtensionTest(unittest.TestCase):
    def test_the_builder_creates_at_a_stated_version(self) -> None:
        schema = RecordingSchema()
        schema.extension("hstore").create_version("1.4").apply()

        self.assertEqual(
            encode(schema.emitted[0]),
            '{"op":"create_extension","extension":"hstore","version":"1.4"}',
        )

    def test_the_builder_creates_at_the_server_default(self) -> None:
        schema = RecordingSchema()
        schema.extension("pgcrypto").create().apply()

        self.assertEqual(
            encode(schema.emitted[0]),
            '{"op":"create_extension","extension":"pgcrypto"}',
        )

    def test_the_builder_records_a_stated_or_default_drop(self) -> None:
        schema = RecordingSchema()
        schema.extension("hstore").drop().was("1.3").apply()
        schema.extension("pgcrypto").drop().was_default().apply()

        self.assertEqual(
            [encode(op) for op in schema.emitted],
            [
                '{"op":"drop_extension","extension":"hstore","from":{"version":"1.3"}}',
                '{"op":"drop_extension","extension":"pgcrypto","from":{}}',
            ],
        )


if __name__ == "__main__":
    unittest.main()
