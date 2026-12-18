"""Ported from sdk/typescript/src/type.test.ts, the runtime half (Python has no compile-time rules)."""

from __future__ import annotations

import unittest

from migr.error import OperationError
from migr.type import TYPE_KINDS, t


class TypeTest(unittest.TestCase):
    """TypeTest holds each logical type to the one canonical spelling docs/ir.md §5.1 permits."""

    def test_each_type_spells_itself_the_one_permitted_way(self) -> None:
        self.assertEqual(
            [
                t.text(),
                t.bool(),
                t.int16(),
                t.int32(),
                t.int64(),
                t.float32(),
                t.float64(),
                t.uuid(),
                t.json(),
                t.timestamp(),
                t.timestamptz(),
                t.date(),
                t.time(),
                t.binary(),
                t.string(255),
                t.decimal(10, 2),
                t.enum("draft", "live"),
                t.array(t.text()),
            ],
            [
                "text",
                "bool",
                "int16",
                "int32",
                "int64",
                "float32",
                "float64",
                "uuid",
                "json",
                "timestamp",
                "timestamptz",
                "date",
                "time",
                "binary",
                "string(255)",
                "decimal(10,2)",
                "enum(draft,live)",
                "array(text)",
            ],
        )

    def test_t_offers_exactly_the_types_the_document_names(self) -> None:
        offered = sorted(name for name in vars(type(t)) if not name.startswith("_"))
        self.assertEqual(offered, sorted(TYPE_KINDS))

    def test_a_parameterized_type_prints_tight(self) -> None:
        self.assertEqual(t.decimal(10, 2), "decimal(10,2)")
        self.assertEqual(t.enum("a", "b", "c"), "enum(a,b,c)")

    def test_an_arrays_element_is_a_full_type(self) -> None:
        self.assertEqual(t.array(t.string(255)), "array(string(255))")
        self.assertEqual(t.array(t.enum("draft", "live")), "array(enum(draft,live))")
        self.assertEqual(t.array(t.array(t.int32())), "array(array(int32))")

    def test_enum_order_is_part_of_the_type(self) -> None:
        self.assertNotEqual(t.enum("a", "b"), t.enum("b", "a"))

    def test_a_string_length_is_a_whole_number_of_at_least_one(self) -> None:
        with self.assertRaisesRegex(OperationError, "at least 1"):
            t.string(0)
        with self.assertRaisesRegex(OperationError, "at least 1"):
            t.string(-3)
        with self.assertRaisesRegex(OperationError, "whole number"):
            t.string(1.5)  # type: ignore[arg-type]

    def test_a_decimals_scale_may_not_exceed_its_precision(self) -> None:
        with self.assertRaisesRegex(OperationError, "scale 5 exceeds precision 2"):
            t.decimal(2, 5)
        with self.assertRaisesRegex(OperationError, "precision must be at least 1"):
            t.decimal(0, 0)
        with self.assertRaisesRegex(OperationError, "must not be negative"):
            t.decimal(10, -1)
        self.assertEqual(t.decimal(10, 10), "decimal(10,10)")

    def test_an_enum_label_is_letters_digits_underscore_and_hyphen(self) -> None:
        with self.assertRaisesRegex(OperationError, "other than letters"):
            t.enum("draft state")
        with self.assertRaisesRegex(OperationError, "other than letters"):
            t.enum("draft,live")
        self.assertEqual(t.enum("in_review", "not-live", "v2"), "enum(in_review,not-live,v2)")

    def test_array_nesting_is_bounded(self) -> None:
        deep = t.int32()
        for _ in range(32):
            deep = t.array(deep)
        self.assertTrue(deep.startswith("array(array("))
        with self.assertRaisesRegex(OperationError, "exceeds the limit of 32"):
            t.array(deep)

    def test_an_enum_label_is_refused_with_a_trailing_newline(self) -> None:
        with self.assertRaisesRegex(OperationError, "other than letters"):
            t.enum("a", "b\n")

    def test_an_enum_label_of_full_width_digits_is_refused(self) -> None:
        with self.assertRaisesRegex(OperationError, "other than letters"):
            t.enum("\uff12")

    def test_an_enum_with_no_labels_or_a_repeat_is_refused(self) -> None:
        with self.assertRaisesRegex(OperationError, "at least one label"):
            t.enum()
        with self.assertRaisesRegex(OperationError, "more than once"):
            t.enum("draft", "draft")


if __name__ == "__main__":
    unittest.main()
