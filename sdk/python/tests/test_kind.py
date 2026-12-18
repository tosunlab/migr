"""Holds the operation vocabulary to docs/ir.md §7.1 and the versions each kind needs."""

from __future__ import annotations

import unittest

from migr.kind import DATA_KINDS, KINDS, VERSION4_KINDS, is_kind, kinds, since


class KindTest(unittest.TestCase):
    """KindTest holds the vocabulary and the irVersion each kind first appears in."""

    def test_there_are_twenty_nine_kinds_in_declaration_order(self) -> None:
        self.assertEqual(len(KINDS), 29)
        self.assertEqual(KINDS[0], "create_table")
        self.assertEqual(KINDS[-1], "data_transform")

    def test_kinds_returns_a_fresh_list_in_order(self) -> None:
        self.assertEqual(kinds(), list(KINDS))
        self.assertIsNot(kinds(), kinds())

    def test_is_kind_reports_membership(self) -> None:
        self.assertTrue(is_kind("create_table"))
        self.assertTrue(is_kind("raw"))
        self.assertFalse(is_kind("descending"))
        self.assertFalse(is_kind(None))
        self.assertFalse(is_kind(7))

    def test_since_states_the_version_that_first_carries_a_kind(self) -> None:
        self.assertEqual(since("create_table"), 1)
        self.assertEqual(since("raw"), 1)
        for kind in DATA_KINDS:
            self.assertEqual(since(kind), 2)
        for kind in VERSION4_KINDS:
            self.assertEqual(since(kind), 4)

    def test_data_and_version4_kinds_are_disjoint_and_declared(self) -> None:
        for kind in DATA_KINDS:
            self.assertIn(kind, KINDS)
        for kind in VERSION4_KINDS:
            self.assertIn(kind, KINDS)
        self.assertEqual(set(DATA_KINDS) & set(VERSION4_KINDS), set())


if __name__ == "__main__":
    unittest.main()
