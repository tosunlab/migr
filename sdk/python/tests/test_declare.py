"""A declared-schema module emits the desired schema through the Schema its declare is given.

A declaration says what the schema should be, run with the same Schema a migration gets; this checks
a declare callback emits through that Schema and that an empty declaration emits nothing.
"""

from __future__ import annotations

import unittest

from migr.declare import Declaration
from migr.type import t

from .support import RecordingSchema, documents


class DeclareTest(unittest.TestCase):
    def test_a_declaration_emits_every_operation_through_the_schema(self) -> None:
        def declare(s) -> None:
            s.create_table("accounts").column("id", t.uuid()).primary_key("id").apply()
            s.table("accounts").add_index("idx_accounts_email", "email").apply()

        decl: Declaration = declare
        schema = RecordingSchema()
        decl(schema)

        self.assertEqual([op.op for op in schema.emitted], ["create_table", "add_index"])
        self.assertEqual(len(documents(schema)), 2)

    def test_an_empty_declaration_emits_nothing(self) -> None:
        def declare(s) -> None:
            return None

        schema = RecordingSchema()
        declare(schema)
        self.assertEqual(schema.emitted, [])


if __name__ == "__main__":
    unittest.main()
