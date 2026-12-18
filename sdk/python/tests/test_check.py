"""Ported from sdk/typescript/src/check.test.ts plus the check halves of the field-level suites.

docs/ir.md §9.1, structure only: required members present and non-empty, lists non-empty and distinct
where required, paired lists the same width, closed sets honoured, either-or members not both set, a
create_table's key naming its own columns, and a drop_column's recorded name matching the drop.
"""

from __future__ import annotations

import unittest

from migr.check import check, check_all, js_blank, js_trim
from migr.column import Column, Default, Generated
from migr.define import (
    ColumnState,
    ColumnsDef,
    CommentDef,
    ForeignKeyDef,
    IndexDef,
    IndexKey,
    SequenceDef,
    TableDef,
    ViewDef,
)
from migr.error import OperationError
from migr.operation import (
    AddCheck,
    AddColumn,
    AddForeignKey,
    AddIndex,
    AddUnique,
    AlterColumn,
    AlterSequence,
    CreateExtension,
    CreateSequence,
    CreateTable,
    DropColumn,
    DropForeignKey,
    DropIndex,
    DropTable,
    DropUnique,
    DropView,
    Raw,
    RenameColumn,
    RenameTable,
    SetComment,
)
from migr.type import t


def _refusal(test: unittest.TestCase, op) -> str:
    """_refusal runs one check that should fail, returning what it failed with."""
    try:
        check(op)
    except Exception as thrown:
        return str(thrown)

    test.fail(f"{op.op} was accepted")
    raise AssertionError


class CheckTest(unittest.TestCase):
    """CheckTest holds check to the structural rules docs/ir.md §9.1 states."""

    def test_a_required_identifier_is_present_and_not_blank(self) -> None:
        self.assertRegex(_refusal(self, Raw(driver="", sql="SELECT 1")), "driver is required")
        self.assertRegex(_refusal(self, Raw(driver="postgres", sql=" ")), "sql is required")
        self.assertRegex(_refusal(self, DropView(view="")), "view is required")
        self.assertRegex(
            _refusal(self, AddCheck(table="t", name="c", expression="")), "expression is required"
        )

    def test_an_empty_comment_is_refused(self) -> None:
        self.assertRegex(_refusal(self, SetComment(table="", comment="x")), "table is required")
        self.assertRegex(_refusal(self, SetComment(table="users", comment="")), '"comment" is empty')
        self.assertRegex(
            _refusal(self, SetComment(table="users", from_=CommentDef(comment=""))),
            '"from.comment" is empty',
        )

    def test_a_required_list_is_non_empty_and_distinct(self) -> None:
        self.assertRegex(
            _refusal(self, AddIndex(table="t", name="i", columns=[])),
            "columns must list at least one column",
        )
        self.assertRegex(
            _refusal(self, AddIndex(table="t", name="i", columns=["a", ""])), r"columns\[1\] is empty"
        )
        self.assertRegex(
            _refusal(self, AddUnique(table="t", name="u", columns=["a", "a"])),
            'columns lists "a" more than once',
        )

    def test_two_lists_that_pair_by_position_are_the_same_width(self) -> None:
        self.assertRegex(
            _refusal(
                self,
                AddForeignKey(
                    table="posts",
                    name="fk",
                    columns=["a", "b"],
                    references_table="users",
                    references_columns=["id"],
                ),
            ),
            "columns has 2 entries but references_columns has 1",
        )

    def test_a_closed_set_is_closed(self) -> None:
        self.assertRegex(
            _refusal(
                self,
                AddColumn(
                    table="t", column=Column(name="c", type=t.text(), default=Default(function="now"))
                ),
            ),
            'unknown default function "now"',
        )
        self.assertRegex(
            _refusal(
                self,
                AddForeignKey(
                    table="posts",
                    name="fk",
                    columns=["a"],
                    references_table="users",
                    references_columns=["id"],
                    on_delete="delete",
                ),
            ),
            'unknown on_delete action "delete"',
        )

    def test_an_either_or_pair_is_not_both_set(self) -> None:
        self.assertRegex(
            _refusal(
                self,
                AddColumn(
                    table="t",
                    column=Column(name="c", type=t.text(), default=Default(literal="x", function="uuid")),
                ),
            ),
            "literal or function, not both",
        )
        self.assertRegex(
            _refusal(self, AddColumn(table="t", column=Column(name="c", type=t.text(), default=Default()))),
            "either literal or function",
        )
        self.assertRegex(
            _refusal(
                self,
                AlterColumn(table="t", column="c", default=Default(literal="x"), drop_default=True),
            ),
            "default and drop_default cannot both be set",
        )
        self.assertRegex(
            _refusal(
                self,
                AlterColumn(
                    table="t",
                    column="c",
                    nullable=True,
                    from_=ColumnState(default=Default(literal="x"), no_default=True),
                ),
            ),
            "from.default and from.no_default cannot both be set",
        )

    def test_a_new_tables_key_names_its_own_columns(self) -> None:
        self.assertRegex(
            _refusal(
                self,
                CreateTable(
                    table="users", columns=[Column(name="id", type=t.uuid())], primary_key=["email"]
                ),
            ),
            r'primary_key\[0\]: "email" is not a column of this table',
        )
        self.assertRegex(
            _refusal(
                self,
                CreateTable(
                    table="users",
                    columns=[Column(name="id", type=t.uuid()), Column(name="id", type=t.text())],
                ),
            ),
            'column "id" is declared more than once',
        )
        self.assertRegex(
            _refusal(self, CreateTable(table="users", columns=[])),
            "columns must list at least one column",
        )

    def test_a_drop_columns_recorded_column_is_the_one_being_dropped(self) -> None:
        self.assertRegex(
            _refusal(
                self,
                DropColumn(
                    table="users", column="email", from_=Column(name="nickname", type=t.text())
                ),
            ),
            r'from.name "nickname" does not name the column being dropped \("email"\)',
        )
        check(DropColumn(table="users", column="email", from_=Column(name="email", type=t.text())))

    def test_a_rename_names_two_different_things(self) -> None:
        self.assertRegex(_refusal(self, RenameTable(from_="users", to="users")), "same from and to")
        self.assertRegex(_refusal(self, RenameTable(from_="", to="people")), "from is required")
        self.assertRegex(
            _refusal(self, RenameColumn(table="t", from_="a", to="a")),
            "column rename has the same from and to",
        )

    def test_an_alteration_that_asks_for_nothing_is_refused(self) -> None:
        self.assertRegex(_refusal(self, AlterColumn(table="t", column="c")), "requests no change")
        check(AlterColumn(table="t", column="c", drop_default=True))
        check(AlterColumn(table="t", column="c", nullable=False))

    def test_what_an_operation_recorded_is_held_to_the_same_rules(self) -> None:
        self.assertRegex(
            _refusal(self, DropTable(table="users", from_=TableDef(columns=[]))),
            "from.columns must list at least one column",
        )
        self.assertRegex(
            _refusal(self, DropIndex(table="t", name="i", from_=IndexDef(columns=["a", "a"]))),
            'from.columns lists "a" more than once',
        )
        self.assertRegex(
            _refusal(self, DropView(view="v", from_=ViewDef(query=""))), "from.query is required"
        )
        self.assertRegex(
            _refusal(
                self,
                DropForeignKey(
                    table="posts",
                    name="fk",
                    from_=ForeignKeyDef(columns=["a"], references_table="", references_columns=["id"]),
                ),
            ),
            "from.references_table is required",
        )

    def test_a_column_carries_a_name_and_a_type(self) -> None:
        self.assertRegex(
            _refusal(self, AddColumn(table="t", column=Column(name="", type=t.text()))),
            "column name is required",
        )
        self.assertRegex(
            _refusal(self, AddColumn(table="t", column=Column(name="c", type=""))),
            'column "c": type is required',
        )
        self.assertRegex(
            _refusal(
                self,
                CreateTable(
                    table="t",
                    columns=[Column(name="id", type=t.uuid()), Column(name="c", type="")],
                ),
            ),
            r'columns\[1\]: column "c": type is required',
        )

    def test_check_all_names_the_offending_operation(self) -> None:
        with self.assertRaises(OperationError) as cm:
            check_all([Raw(driver="postgres", sql="SELECT 1"), DropView(view="")])
        self.assertRegex(str(cm.exception), r"invalid operation 2 \(drop_view\): view is required")
        self.assertEqual(cm.exception.operation, "2 (drop_view)")


class SequenceCheckTest(unittest.TestCase):
    """SequenceCheckTest holds the sequence rules, number and int alike behaving the same."""

    def test_an_attribute_is_held_to_the_same_rule_however_spelled(self) -> None:
        self.assertRegex(_refusal(self, CreateSequence(sequence="s", increment=0)), "never moves")
        self.assertRegex(
            _refusal(
                self, AlterSequence(sequence="s", set=SequenceDef(cache=5), from_=SequenceDef(cache=5))
            ),
            "nothing to alter",
        )

    def test_stating_the_engines_own_extreme_counts_as_leaving_the_bound_out(self) -> None:
        self.assertRegex(
            _refusal(
                self,
                AlterSequence(
                    sequence="s", set=SequenceDef(max=9223372036854775807), from_=SequenceDef()
                ),
            ),
            "nothing to alter",
        )
        self.assertRegex(
            _refusal(
                self,
                AlterSequence(
                    sequence="s",
                    set=SequenceDef(increment=-1, min=-9223372036854775808),
                    from_=SequenceDef(increment=-1),
                ),
            ),
            "nothing to alter",
        )


class GeneratedCheckTest(unittest.TestCase):
    """GeneratedCheckTest holds a generated column to its expression, storage and no-default rule."""

    def test_a_generated_column_that_also_states_a_default_is_refused(self) -> None:
        self.assertRegex(
            _refusal(
                self,
                AddColumn(
                    table="t",
                    column=Column(
                        name="c",
                        type=t.text(),
                        default=Default(literal="x"),
                        generated=Generated(expression="lower(x)", storage="stored"),
                    ),
                ),
            ),
            "takes no default",
        )

    def test_a_generated_column_names_what_it_computes_and_where(self) -> None:
        self.assertRegex(
            _refusal(
                self,
                AddColumn(
                    table="t",
                    column=Column(
                        name="c", type=t.text(), generated=Generated(expression="  ", storage="stored")
                    ),
                ),
            ),
            "generated.expression is required",
        )
        self.assertRegex(
            _refusal(
                self,
                AddColumn(
                    table="t",
                    column=Column(
                        name="c",
                        type=t.text(),
                        generated=Generated(expression="lower(x)", storage="cached"),
                    ),
                ),
            ),
            "neither",
        )


class CommentCheckTest(unittest.TestCase):
    """CommentCheckTest holds an empty inline comment to refusal, in the object and its from-def."""

    def test_an_empty_inline_comment_is_refused(self) -> None:
        self.assertRegex(
            _refusal(self, CreateTable(table="t", columns=[Column(name="c", type=t.text())], comment="")),
            '"comment" is empty',
        )
        self.assertRegex(
            _refusal(
                self, CreateTable(table="t", columns=[Column(name="c", type=t.text(), comment="")])
            ),
            '"comment" is empty',
        )
        self.assertRegex(
            _refusal(self, AddColumn(table="t", column=Column(name="c", type=t.text(), comment=""))),
            '"comment" is empty',
        )
        self.assertRegex(
            _refusal(
                self,
                DropTable(
                    table="t", from_=TableDef(columns=[Column(name="c", type=t.text())], comment="")
                ),
            ),
            '"from.comment" is empty',
        )


class ExtensionCheckTest(unittest.TestCase):
    """ExtensionCheckTest holds an extension version to being neither empty nor padded."""

    def test_an_empty_or_padded_version_is_refused(self) -> None:
        for version in ["", " 1.4", "1.4 "]:
            self.assertRegex(
                _refusal(self, CreateExtension(extension="hstore", version=version)),
                "empty or padded",
            )


class IndexCheckTest(unittest.TestCase):
    """IndexCheckTest holds an index to naming its key exactly one way, non-blank, not lone-unique."""

    def test_an_index_that_names_its_key_badly_is_refused(self) -> None:
        self.assertRegex(
            _refusal(self, AddIndex(table="t", name="i", columns=["c"], unique=True)), "add_unique"
        )
        self.assertRegex(
            _refusal(self, AddIndex(table="t", name="i", keys=[IndexKey(column="c")])),
            "key with an expression",
        )
        self.assertRegex(
            _refusal(self, AddIndex(table="t", name="i", keys=[IndexKey(column="c", expression="x")])),
            "exactly one",
        )
        self.assertRegex(
            _refusal(
                self, AddIndex(table="t", name="i", keys=[IndexKey(column=" ", expression="lower(c)")])
            ),
            "exactly one",
        )
        self.assertRegex(
            _refusal(self, AddIndex(table="t", name="i", columns=["c"], where="   ")), "where is blank"
        )
        self.assertRegex(
            _refusal(
                self,
                AddIndex(table="t", name="i", columns=["c"], keys=[IndexKey(expression="lower(c)")]),
            ),
            "not both",
        )


class LiteralCheckTest(unittest.TestCase):
    """LiteralCheckTest holds a default literal to being a string, docs/ir.md §3.5."""

    def test_a_non_string_literal_is_refused_naming_the_column(self) -> None:
        for bad in [0, False, 1.5]:
            self.assertRegex(
                _refusal(
                    self, AddColumn(table="t", column=Column(name="c", type=t.text(), default=Default(literal=bad)))
                ),
                'column "c": default literal is carried as a string',
            )


class ListShapeCheckTest(unittest.TestCase):
    """ListShapeCheckTest holds a bare string where a list of names is required to refusal."""

    def test_a_bare_string_is_refused_where_a_column_list_is_required(self) -> None:
        self.assertRegex(
            _refusal(
                self,
                AddForeignKey(
                    table="posts",
                    name="fk",
                    columns="person_id",
                    references_table="people",
                    references_columns=["id"],
                ),
            ),
            "columns must be a list of columns, not a single string",
        )
        self.assertRegex(
            _refusal(self, DropUnique(table="t", name="u", from_=ColumnsDef(columns="email"))),
            "from.columns must be a list of columns, not a single string",
        )
        self.assertRegex(
            _refusal(
                self,
                CreateTable(
                    table="users", columns=[Column(name="id", type=t.uuid())], primary_key="id"
                ),
            ),
            "primary_key must be a list of columns, not a single string",
        )


class JsBlankTest(unittest.TestCase):
    """JsBlankTest holds js_trim and js_blank to the JS trim set, not Python str.strip."""

    def test_js_trim_strips_the_js_whitespace_set(self) -> None:
        self.assertEqual(js_trim("\ufeff x \u2028"), "x")
        self.assertTrue(js_blank("\u00a0\u2000\u3000\ufeff"))

    def test_js_blank_does_not_treat_the_python_only_characters_as_blank(self) -> None:
        self.assertFalse(js_blank("\x1f"))
        self.assertFalse(js_blank("\x85"))
        self.assertFalse(js_trim("\ufeff") == "\ufeff")

    def test_a_bom_only_identifier_is_refused_as_blank(self) -> None:
        self.assertRegex(_refusal(self, DropView(view="\ufeff")), "view is required")


if __name__ == "__main__":
    unittest.main()
