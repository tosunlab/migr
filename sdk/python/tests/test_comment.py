"""A comment is a field the chain carries inline on a created table and an added column."""

from __future__ import annotations

import unittest

from migr.operation import encode
from migr.type import t

from .support import RecordingSchema


class CommentTest(unittest.TestCase):
    def test_the_builder_comments_a_new_table_and_its_columns_inline(self) -> None:
        schema = RecordingSchema()
        schema.create_table("users").commented("everyone who can sign in").column(
            "id", t.uuid()
        ).column("email", t.string(255)).commented("where receipts go").primary_key("id").apply()

        self.assertEqual(
            encode(schema.emitted[0]),
            '{"op":"create_table","table":"users","columns":'
            '[{"name":"id","type":"uuid","nullable":false},'
            '{"name":"email","type":"string(255)","nullable":false,"comment":"where receipts go"}],'
            '"primary_key":["id"],"comment":"everyone who can sign in"}',
        )

    def test_the_builder_comments_an_added_column_inline(self) -> None:
        schema = RecordingSchema()
        schema.table("users").add_column("plan", t.string(32)).null().commented("the tier").apply()

        self.assertEqual(
            encode(schema.emitted[0]),
            '{"op":"add_column","table":"users","column":'
            '{"name":"plan","type":"string(32)","nullable":true,"comment":"the tier"}}',
        )

    def test_the_builder_records_a_comment_it_replaced(self) -> None:
        schema = RecordingSchema()
        schema.table("people").comment("everyone").was_none().comment_column(
            "note", "a note"
        ).was("the note").apply()

        self.assertEqual(
            [encode(op) for op in schema.emitted],
            [
                '{"op":"set_comment","table":"people","comment":"everyone","from":{}}',
                '{"op":"set_comment","table":"people","column":"note","comment":"a note",'
                '"from":{"comment":"the note"}}',
            ],
        )


if __name__ == "__main__":
    unittest.main()
