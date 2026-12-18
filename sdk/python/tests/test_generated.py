"""generated is a field on a Column the chain carries on a created table and an added column."""

from __future__ import annotations

import unittest

from migr.operation import encode
from migr.type import t

from .support import RecordingSchema


class GeneratedTest(unittest.TestCase):
    def test_the_builder_generates_a_stored_column_of_a_new_table(self) -> None:
        schema = RecordingSchema()
        schema.create_table("sales").column("price", t.int64()).column(
            "tax", t.int64()
        ).generated_stored("price * 0.2").primary_key("price").apply()

        self.assertEqual(
            encode(schema.emitted[0]),
            '{"op":"create_table","table":"sales","columns":'
            '[{"name":"price","type":"int64","nullable":false},'
            '{"name":"tax","type":"int64","nullable":false,'
            '"generated":{"expression":"price * 0.2","storage":"stored"}}],'
            '"primary_key":["price"]}',
        )

    def test_the_builder_generates_a_virtual_added_column(self) -> None:
        schema = RecordingSchema()
        schema.table("users").add_column("initials", t.string(4)).null().generated_virtual(
            "left(name, 1)"
        ).apply()

        self.assertEqual(
            encode(schema.emitted[0]),
            '{"op":"add_column","table":"users","column":'
            '{"name":"initials","type":"string(4)","nullable":true,'
            '"generated":{"expression":"left(name, 1)","storage":"virtual"}}}',
        )


if __name__ == "__main__":
    unittest.main()
