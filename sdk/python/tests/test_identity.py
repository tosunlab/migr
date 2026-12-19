"""identity is a field on a Column the chain carries on a created table and an added column."""

from __future__ import annotations

import unittest

from migr.check import check
from migr.column import Column, Default, Generated, literal
from migr.error import OperationError
from migr.operation import AddColumn, CreateTable, DropColumn, DropTable, encode
from migr.schema import operation_since
from migr.define import TableDef
from migr.type import t
from migr.version import IR_VERSION

from .support import RecordingSchema


class IdentityTest(unittest.TestCase):
    def test_an_identity_column_raises_the_version_to_four(self) -> None:
        plain = AddColumn(table="t", column=Column(name="c", type=t.int64()))
        self.assertEqual(operation_since(plain), 1)

        carriers = [
            CreateTable(
                table="t",
                columns=[Column(name="id", type=t.int64(), identity="by_default")],
            ),
            AddColumn(table="t", column=Column(name="id", type=t.int64(), identity="always")),
            DropTable(
                table="t",
                from_=TableDef(
                    columns=[Column(name="id", type=t.int64(), identity="by_default")]
                ),
            ),
            DropColumn(
                table="t",
                column="id",
                from_=Column(name="id", type=t.int64(), identity="always"),
            ),
        ]
        for op in carriers:
            self.assertEqual(operation_since(op), 4)

        self.assertGreaterEqual(IR_VERSION, 4)

    def test_the_builder_numbers_an_identity_key_of_a_new_table(self) -> None:
        schema = RecordingSchema()
        schema.create_table("tickets").column("id", t.int64()).identity().column(
            "title", t.string(255)
        ).primary_key("id").apply()

        self.assertEqual(
            encode(schema.emitted[0]),
            '{"op":"create_table","table":"tickets","columns":'
            '[{"name":"id","type":"int64","nullable":false,"identity":"by_default"},'
            '{"name":"title","type":"string(255)","nullable":false}],'
            '"primary_key":["id"]}',
        )

    def test_the_builder_numbers_an_always_identity_added_column(self) -> None:
        schema = RecordingSchema()
        schema.table("users").add_column("number", t.int64()).identity_always().apply()

        self.assertEqual(
            encode(schema.emitted[0]),
            '{"op":"add_column","table":"users","column":'
            '{"name":"number","type":"int64","nullable":false,"identity":"always"}}',
        )

    def test_an_identity_column_names_its_counter_legally(self) -> None:
        cases = [
            (Column(name="id", type=t.int64(), identity="sometimes"), "neither"),
            (
                Column(name="id", type=t.text(), identity="by_default"),
                "numbers an int16, int32 or int64",
            ),
            (
                Column(name="id", type=t.int64(), nullable=True, identity="by_default"),
                "cannot be nullable",
            ),
            (
                Column(
                    name="id",
                    type=t.int64(),
                    default=literal("1"),
                    identity="by_default",
                ),
                "takes no default",
            ),
            (
                Column(
                    name="id",
                    type=t.int64(),
                    identity="by_default",
                    generated=Generated(expression="x", storage="stored"),
                ),
                "either generated or an identity",
            ),
        ]
        for column, says in cases:
            with self.subTest(says=says):
                with self.assertRaises(OperationError) as caught:
                    check(AddColumn(table="t", column=column))
                self.assertIn(says, str(caught.exception))


if __name__ == "__main__":
    unittest.main()
