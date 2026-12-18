"""keys, where and unique are irVersion 4's additions to add_index, built by the chain."""

from __future__ import annotations

import unittest

from migr.builder import columns, expr, key
from migr.operation import encode
from migr.type import t

from .support import RecordingSchema


class IndexesTest(unittest.TestCase):
    def test_the_builder_builds_a_partial_unique_index(self) -> None:
        schema = RecordingSchema()
        schema.table("users").add_index("uq_users_live_email", "email").where(
            "deleted_at IS NULL"
        ).unique().apply()

        self.assertEqual(
            encode(schema.emitted[0]),
            '{"op":"add_index","table":"users","name":"uq_users_live_email","columns":["email"],'
            '"where":"deleted_at IS NULL","unique":true}',
        )

    def test_the_builder_builds_an_expression_index(self) -> None:
        schema = RecordingSchema()
        schema.table("users").add_index_on(
            "idx_users_lower_email", key("tenant_id"), expr("lower(email)")
        ).apply()

        self.assertEqual(
            encode(schema.emitted[0]),
            '{"op":"add_index","table":"users","name":"idx_users_lower_email",'
            '"keys":[{"column":"tenant_id"},{"expression":"lower(email)"}]}',
        )

    def test_a_key_of_only_columns_is_spelled_columns(self) -> None:
        schema = RecordingSchema()
        schema.table("users").add_index_on(
            "idx_users_email", key("tenant_id"), key("email")
        ).apply()

        self.assertEqual(
            encode(schema.emitted[0]),
            '{"op":"add_index","table":"users","name":"idx_users_email",'
            '"columns":["tenant_id","email"]}',
        )

    def test_drop_index_accepts_the_columns_spelling(self) -> None:
        schema = RecordingSchema()
        schema.table("users").drop_index("idx_users_email").was(columns("email")).apply()

        self.assertEqual(
            encode(schema.emitted[0]),
            '{"op":"drop_index","table":"users","name":"idx_users_email","from":{"columns":["email"]}}',
        )


if __name__ == "__main__":
    unittest.main()
