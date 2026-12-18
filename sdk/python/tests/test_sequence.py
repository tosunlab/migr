"""The chain builds the sequence operations irVersion 4 added: create, alter and drop."""

from __future__ import annotations

import unittest

from migr.define import SequenceDef
from migr.operation import encode
from migr.type import t  # noqa: F401  (kept for parity with the other feature suites)

from .support import RecordingSchema


class SequenceTest(unittest.TestCase):
    def test_a_declaration_may_create_a_sequence(self) -> None:
        schema = RecordingSchema()
        schema.sequence("invoice_numbers").create(SequenceDef(start=1000, cache=20)).apply()

        self.assertEqual(
            encode(schema.emitted[0]),
            '{"op":"create_sequence","sequence":"invoice_numbers","start":"1000","cache":"20"}',
        )

    def test_the_chain_alters_and_records_how_it_counted(self) -> None:
        schema = RecordingSchema()
        schema.sequence("invoice_numbers").alter(SequenceDef(start=1000, increment=10)).was(
            SequenceDef(start=1000)
        ).apply()

        self.assertEqual(
            encode(schema.emitted[0]),
            '{"op":"alter_sequence","sequence":"invoice_numbers",'
            '"set":{"start":"1000","increment":"10"},"from":{"start":"1000"}}',
        )

    def test_the_chain_drops_and_records_how_it_counted(self) -> None:
        schema = RecordingSchema()
        schema.sequence("invoice_numbers").drop().was(SequenceDef(start=1000, cache=20)).apply()

        self.assertEqual(
            encode(schema.emitted[0]),
            '{"op":"drop_sequence","sequence":"invoice_numbers","from":{"start":"1000","cache":"20"}}',
        )


if __name__ == "__main__":
    unittest.main()
