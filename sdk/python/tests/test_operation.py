"""The codec and the version helpers, ported from the operation-level TS test suites.

Covers encode/decode round trips (spec.test.ts holds the document vectors), the int64 string rule
(sequence.test.ts), and carries_comment / carries_generated / extended_index, which are what
schema's operation_since reads to raise the irVersion a field needs.
"""

from __future__ import annotations

import json
import unittest

from migr.column import Column, Default, Generated, literal
from migr.define import IndexDef, IndexKey, SequenceDef, TableDef
from migr.error import OperationError
from migr.operation import (
    AddColumn,
    AddIndex,
    CopyColumn,
    CreateExtension,
    CreateSequence,
    CreateTable,
    DataBackfill,
    DataCopy,
    DataTransform,
    DropIndex,
    DropTable,
    Raw,
    carries_comment,
    carries_generated,
    decode,
    document_of,
    encode,
    extended_index,
    stringify,
)
from migr.type import t


def _roundtrip(op) -> None:
    """_roundtrip asserts an operation survives decode(encode(op)) byte for byte."""
    text = encode(op)
    back = decode(json.loads(text))
    assert encode(back) == text, f"{op.op} did not round-trip: {text} != {encode(back)}"


class OperationCodecTest(unittest.TestCase):
    """OperationCodecTest holds encode/decode to the exact bytes docs/ir.md §3 fixes."""

    def test_a_create_table_round_trips(self) -> None:
        op = CreateTable(
            table="users",
            columns=[
                Column(name="id", type=t.uuid()),
                Column(name="email", type=t.string(255), nullable=True, default=literal("x")),
            ],
            primary_key=["id"],
            comment="all",
        )
        self.assertEqual(
            encode(op),
            '{"op":"create_table","table":"users","columns":'
            '[{"name":"id","type":"uuid","nullable":false},'
            '{"name":"email","type":"string(255)","nullable":true,"default":{"literal":"x"}}],'
            '"primary_key":["id"],"comment":"all"}',
        )
        _roundtrip(op)

    def test_document_of_writes_op_first(self) -> None:
        op = Raw(driver="postgres", sql="SELECT 1")
        document = document_of(op)
        self.assertEqual(list(document.keys())[0], "op")
        self.assertEqual(document["op"], "raw")

    def test_an_undeclared_member_is_refused_not_skipped(self) -> None:
        with self.assertRaisesRegex(OperationError, '"descending"'):
            decode({"op": "add_index", "table": "t", "name": "i", "columns": ["c"], "descending": True})

    def test_an_unknown_op_is_refused(self) -> None:
        with self.assertRaisesRegex(OperationError, "is not an operation this IR version defines"):
            decode({"op": "teleport_table", "table": "t"})

    def test_a_member_that_should_be_an_object_or_list_is_refused(self) -> None:
        with self.assertRaisesRegex(OperationError, "is not a list"):
            decode({"op": "create_table", "table": "t", "columns": {"name": "c"}})
        with self.assertRaisesRegex(OperationError, "is not an object"):
            decode({"op": "add_column", "table": "t", "column": ["c"]})

    def test_a_required_member_absent_is_refused(self) -> None:
        with self.assertRaisesRegex(OperationError, 'states no "columns"'):
            decode({"op": "create_table", "table": "t"})

    def test_nullable_is_emitted_even_when_false_and_omitted_in_input_round_trips(self) -> None:
        back = decode({"op": "add_column", "table": "t", "column": {"name": "c", "type": "text"}})
        self.assertEqual(
            encode(back),
            '{"op":"add_column","table":"t","column":{"name":"c","type":"text","nullable":false}}',
        )


class SequenceCodecTest(unittest.TestCase):
    """SequenceCodecTest holds the int64 decimal-string rule docs/ir.md §3.5 fixes."""

    def test_a_bound_at_the_far_end_of_int64_travels_and_returns_exactly(self) -> None:
        op = CreateSequence(sequence="s", min=-9223372036854775808, max=9223372036854775807)
        document = encode(op)
        self.assertEqual(
            document,
            '{"op":"create_sequence","sequence":"s","min":"-9223372036854775808","max":"9223372036854775807"}',
        )
        back = decode(json.loads(document))
        self.assertEqual(back.min, -9223372036854775808)
        self.assertEqual(back.max, 9223372036854775807)

    def test_an_attribute_emits_a_decimal_string(self) -> None:
        self.assertEqual(
            encode(CreateSequence(sequence="s", start=1000)),
            '{"op":"create_sequence","sequence":"s","start":"1000"}',
        )

    def test_an_attribute_beyond_int64_is_refused_on_the_way_out(self) -> None:
        with self.assertRaisesRegex(OperationError, "does not fit in a 64-bit integer"):
            encode(CreateSequence(sequence="s", max=9223372036854775808))

    def test_a_non_canonical_decimal_is_refused_on_the_way_in(self) -> None:
        for start in ["0100", "-0", "+5", "1.0", "ten"]:
            with self.assertRaisesRegex(OperationError, "canonical decimal integer"):
                decode({"op": "create_sequence", "sequence": "s", "start": start})

    def test_a_string_beyond_int64_is_refused_on_the_way_in(self) -> None:
        with self.assertRaisesRegex(OperationError, "does not fit in a 64-bit integer"):
            decode({"op": "create_sequence", "sequence": "s", "max": "9223372036854775808"})

    def test_a_decimal_with_a_trailing_newline_is_refused_on_the_way_in(self) -> None:
        with self.assertRaisesRegex(OperationError, "canonical decimal integer"):
            decode({"op": "create_sequence", "sequence": "s", "start": "1000\n"})

    def test_an_alter_sequence_with_no_set_is_refused_on_decode(self) -> None:
        with self.assertRaisesRegex(OperationError, "set"):
            decode({"op": "alter_sequence", "sequence": "s", "from": {"start": "1"}})


class ExtensionCodecTest(unittest.TestCase):
    """ExtensionCodecTest holds an extension's optional version to its single-string shape."""

    def test_an_extension_installs_at_the_server_default_when_no_version_is_stated(self) -> None:
        self.assertEqual(
            encode(CreateExtension(extension="pgcrypto")),
            '{"op":"create_extension","extension":"pgcrypto"}',
        )

    def test_an_extension_states_the_version_inline(self) -> None:
        self.assertEqual(
            encode(CreateExtension(extension="hstore", version="1.4")),
            '{"op":"create_extension","extension":"hstore","version":"1.4"}',
        )


class RawCodecTest(unittest.TestCase):
    """RawCodecTest holds raw's no_transaction, which irVersion 3 added as a field, not a kind."""

    def test_a_false_flag_is_omitted(self) -> None:
        self.assertEqual(
            encode(Raw(driver="postgres", sql="SELECT 1", no_transaction=False)),
            '{"op":"raw","driver":"postgres","sql":"SELECT 1"}',
        )

    def test_a_true_flag_is_carried(self) -> None:
        self.assertEqual(
            encode(Raw(driver="postgres", sql="VACUUM", no_transaction=True)),
            '{"op":"raw","driver":"postgres","sql":"VACUUM","no_transaction":true}',
        )


class InlineFieldTest(unittest.TestCase):
    """InlineFieldTest holds the irVersion-4 inline fields and the helpers schema reads for them."""

    def test_a_comment_on_a_new_object_is_one_operation(self) -> None:
        self.assertEqual(
            encode(
                CreateTable(table="t", columns=[Column(name="c", type=t.text())], comment="x")
            ),
            '{"op":"create_table","table":"t","columns":[{"name":"c","type":"text","nullable":false}],"comment":"x"}',
        )

    def test_carries_comment_reports_an_inline_comment(self) -> None:
        self.assertFalse(
            carries_comment(CreateTable(table="t", columns=[Column(name="c", type=t.text())]))
        )
        self.assertTrue(
            carries_comment(
                CreateTable(table="t", columns=[Column(name="c", type=t.text())], comment="who")
            )
        )
        self.assertTrue(
            carries_comment(
                CreateTable(table="t", columns=[Column(name="c", type=t.text(), comment="name")])
            )
        )
        self.assertTrue(
            carries_comment(
                AddColumn(table="t", column=Column(name="c", type=t.text(), comment="added"))
            )
        )
        self.assertTrue(
            carries_comment(
                DropTable(
                    table="t",
                    from_=TableDef(columns=[Column(name="c", type=t.text())], comment="was"),
                )
            )
        )

    def test_a_generated_column_is_one_operation(self) -> None:
        self.assertEqual(
            encode(
                AddColumn(
                    table="t",
                    column=Column(
                        name="c",
                        type=t.text(),
                        generated=Generated(expression="lower(x)", storage="stored"),
                    ),
                )
            ),
            '{"op":"add_column","table":"t","column":{"name":"c","type":"text","nullable":false,'
            '"generated":{"expression":"lower(x)","storage":"stored"}}}',
        )

    def test_carries_generated_reports_a_generated_column(self) -> None:
        self.assertFalse(
            carries_generated(AddColumn(table="t", column=Column(name="c", type=t.text())))
        )
        self.assertTrue(
            carries_generated(
                AddColumn(
                    table="t",
                    column=Column(
                        name="c",
                        type=t.text(),
                        generated=Generated(expression="lower(x)", storage="virtual"),
                    ),
                )
            )
        )

    def test_extended_index_reports_keys_where_or_unique(self) -> None:
        self.assertFalse(extended_index(AddIndex(table="t", name="i", columns=["c"])))
        self.assertTrue(extended_index(AddIndex(table="t", name="i", columns=["c"], where="a > 0")))
        self.assertTrue(
            extended_index(AddIndex(table="t", name="i", keys=[IndexKey(expression="lower(c)")]))
        )
        self.assertTrue(
            extended_index(
                DropIndex(table="t", name="i", from_=IndexDef(keys=[IndexKey(expression="lower(c)")]))
            )
        )

    def test_drop_index_records_the_whole_definition(self) -> None:
        self.assertEqual(
            encode(
                DropIndex(
                    table="users",
                    name="uq_users_live_email",
                    from_=IndexDef(
                        keys=[IndexKey(expression="lower(email)")],
                        where="deleted_at IS NULL",
                        unique=True,
                    ),
                )
            ),
            '{"op":"drop_index","table":"users","name":"uq_users_live_email","from":'
            '{"keys":[{"expression":"lower(email)"}],"where":"deleted_at IS NULL","unique":true}}',
        )


class DataCodecTest(unittest.TestCase):
    """DataCodecTest holds the three data operations to their round trips."""

    def test_data_copy_round_trips(self) -> None:
        op = DataCopy(
            from_="people",
            to="people_archive",
            columns=[CopyColumn(from_="id", to="id"), CopyColumn(from_="name", to="name")],
        )
        self.assertEqual(
            encode(op),
            '{"op":"data_copy","from":"people","to":"people_archive","columns":'
            '[{"from":"id","to":"id"},{"from":"name","to":"name"}]}',
        )
        _roundtrip(op)

    def test_data_backfill_round_trips(self) -> None:
        op = DataBackfill(table="t", column="c", type=t.text(), value=literal("x"))
        self.assertEqual(
            encode(op),
            '{"op":"data_backfill","table":"t","column":"c","type":"text","value":{"literal":"x"}}',
        )
        _roundtrip(op)

    def test_data_transform_round_trips(self) -> None:
        op = DataTransform(table="t", column="c", type=t.text(), from_="raw", function="lower")
        self.assertEqual(
            encode(op),
            '{"op":"data_transform","table":"t","column":"c","type":"text","from":"raw","function":"lower"}',
        )
        _roundtrip(op)


class StringifyTest(unittest.TestCase):
    """StringifyTest holds stringify to JSON.stringify for the values this SDK emits."""

    def test_a_lone_surrogate_is_escaped_as_json_stringify_does(self) -> None:
        self.assertEqual(stringify("\ud83d"), '"\\ud83d"')
        self.assertEqual(stringify("ok\udc00end"), '"ok\\udc00end"')
        stringify("\ud800\ud801").encode("utf-8")

    def test_nan_and_the_infinities_render_as_null(self) -> None:
        self.assertEqual(
            stringify(["a", float("nan"), float("inf"), float("-inf")]), '["a",null,null,null]'
        )

    def test_a_paired_non_bmp_character_stays_utf8(self) -> None:
        self.assertEqual(stringify("\U0001f600"), '"\U0001f600"')

    def test_encode_with_a_lone_surrogate_is_utf8_encodable(self) -> None:
        op = AddIndex(table="t", name="i", where="x = '\ud83d'", columns=["c"])
        text = encode(op)
        text.encode("utf-8")
        self.assertIn("\\ud83d", text)


if __name__ == "__main__":
    unittest.main()
