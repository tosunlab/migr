"""no_transaction marks the raw statement just added and no other."""

from __future__ import annotations

import unittest

from migr.operation import encode

from .support import RecordingSchema


class NoTransactionTest(unittest.TestCase):
    def test_no_transaction_marks_the_statement_just_added_and_no_other(self) -> None:
        schema = RecordingSchema()
        schema.raw("postgres", "CREATE TABLE t (c int)").raw(
            "postgres", "CREATE INDEX CONCURRENTLY i ON t (c)"
        ).no_transaction().raw("postgres", "ANALYZE t").apply()

        self.assertEqual(
            [encode(op) for op in schema.emitted],
            [
                '{"op":"raw","driver":"postgres","sql":"CREATE TABLE t (c int)"}',
                '{"op":"raw","driver":"postgres","sql":"CREATE INDEX CONCURRENTLY i ON t (c)",'
                '"no_transaction":true}',
                '{"op":"raw","driver":"postgres","sql":"ANALYZE t"}',
            ],
        )


if __name__ == "__main__":
    unittest.main()
