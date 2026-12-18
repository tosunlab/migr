"""The builder covers the v1 operation set and emits what a hand-written literal does.

A chain and the operation written out emit the same bytes, which this asserts for every kind, plus
the two structural conventions: an unqualified column is NOT NULL, and a rename moves the name.
"""

from __future__ import annotations

import unittest

from migr.column import Column, call, literal
from migr.define import (
    CheckDef,
    ColumnState,
    ForeignKeyDef,
    SequenceDef,
    TableDef,
    ViewDef,
)
from migr.kind import KINDS
from migr.operation import CopyColumn, encode
from migr.type import t

from .support import RecordingSchema, canonical, documents

CHAINS = {
    "create_table": (
        lambda s: s.create_table("users")
        .column("id", t.uuid())
        .column("email", t.string(255))
        .column("created_at", t.timestamptz())
        .null()
        .default(call("current_timestamp"))
        .primary_key("id")
        .apply(),
        {
            "op": "create_table",
            "table": "users",
            "columns": [
                {"name": "id", "type": "uuid"},
                {"name": "email", "type": "string(255)"},
                {
                    "name": "created_at",
                    "type": "timestamptz",
                    "nullable": True,
                    "default": {"function": "current_timestamp"},
                },
            ],
            "primary_key": ["id"],
        },
    ),
    "drop_table": (
        lambda s: s.table("users")
        .drop()
        .was(TableDef(columns=[Column(name="id", type=t.uuid())], primary_key=["id"]))
        .apply(),
        {
            "op": "drop_table",
            "table": "users",
            "from": {"columns": [{"name": "id", "type": "uuid"}], "primary_key": ["id"]},
        },
    ),
    "rename_table": (
        lambda s: s.table("users").rename_to("people").apply(),
        {"op": "rename_table", "from": "users", "to": "people"},
    ),
    "add_column": (
        lambda s: s.table("users").add_column("email", t.string(255)).not_null().apply(),
        {"op": "add_column", "table": "users", "column": {"name": "email", "type": "string(255)"}},
    ),
    "drop_column": (
        lambda s: s.table("users")
        .drop_column("email")
        .was(Column(name="email", type=t.string(255)))
        .apply(),
        {
            "op": "drop_column",
            "table": "users",
            "column": "email",
            "from": {"name": "email", "type": "string(255)"},
        },
    ),
    "rename_column": (
        lambda s: s.table("users").rename_column("email", "address").apply(),
        {"op": "rename_column", "table": "users", "from": "email", "to": "address"},
    ),
    "alter_column": (
        lambda s: s.table("users")
        .alter_column("email")
        .type(t.string(512))
        .was_type(t.string(255))
        .apply(),
        {
            "op": "alter_column",
            "table": "users",
            "column": "email",
            "type": "string(512)",
            "from": {"type": "string(255)"},
        },
    ),
    "add_index": (
        lambda s: s.table("users").add_index("idx_users_email", "email").apply(),
        {"op": "add_index", "table": "users", "name": "idx_users_email", "columns": ["email"]},
    ),
    "drop_index": (
        lambda s: s.table("users")
        .drop_index("idx_users_email")
        .was(__import__("migr.builder", fromlist=["columns"]).columns("email"))
        .apply(),
        {
            "op": "drop_index",
            "table": "users",
            "name": "idx_users_email",
            "from": {"columns": ["email"]},
        },
    ),
    "add_foreign_key": (
        lambda s: s.table("posts")
        .add_foreign_key("fk_posts_author", ["author_id"], "users", ["id"])
        .on_delete("cascade")
        .apply(),
        {
            "op": "add_foreign_key",
            "table": "posts",
            "name": "fk_posts_author",
            "columns": ["author_id"],
            "references_table": "users",
            "references_columns": ["id"],
            "on_delete": "cascade",
        },
    ),
    "drop_foreign_key": (
        lambda s: s.table("posts")
        .drop_foreign_key("fk_posts_author")
        .was(
            ForeignKeyDef(
                columns=["author_id"],
                references_table="users",
                references_columns=["id"],
                on_delete="cascade",
            )
        )
        .apply(),
        {
            "op": "drop_foreign_key",
            "table": "posts",
            "name": "fk_posts_author",
            "from": {
                "columns": ["author_id"],
                "references_table": "users",
                "references_columns": ["id"],
                "on_delete": "cascade",
            },
        },
    ),
    "add_unique": (
        lambda s: s.table("users").add_unique("uq_users_email", "email").apply(),
        {"op": "add_unique", "table": "users", "name": "uq_users_email", "columns": ["email"]},
    ),
    "drop_unique": (
        lambda s: s.table("users")
        .drop_unique("uq_users_email")
        .was(__import__("migr.builder", fromlist=["columns"]).columns("email"))
        .apply(),
        {
            "op": "drop_unique",
            "table": "users",
            "name": "uq_users_email",
            "from": {"columns": ["email"]},
        },
    ),
    "add_check": (
        lambda s: s.table("orders").add_check("ck_orders_total", "total >= 0").apply(),
        {"op": "add_check", "table": "orders", "name": "ck_orders_total", "expression": "total >= 0"},
    ),
    "drop_check": (
        lambda s: s.table("orders")
        .drop_check("ck_orders_total")
        .was(CheckDef(expression="total >= 0"))
        .apply(),
        {
            "op": "drop_check",
            "table": "orders",
            "name": "ck_orders_total",
            "from": {"expression": "total >= 0"},
        },
    ),
    "add_primary_key": (
        lambda s: s.table("users").add_primary_key("pk_users", "id").apply(),
        {"op": "add_primary_key", "table": "users", "name": "pk_users", "columns": ["id"]},
    ),
    "drop_primary_key": (
        lambda s: s.table("users")
        .drop_primary_key("pk_users")
        .was(__import__("migr.builder", fromlist=["columns"]).columns("id"))
        .apply(),
        {
            "op": "drop_primary_key",
            "table": "users",
            "name": "pk_users",
            "from": {"columns": ["id"]},
        },
    ),
    "create_view": (
        lambda s: s.view("active_users").create("SELECT id FROM users WHERE active").apply(),
        {"op": "create_view", "view": "active_users", "query": "SELECT id FROM users WHERE active"},
    ),
    "drop_view": (
        lambda s: s.view("active_users")
        .drop()
        .was("SELECT id FROM users WHERE active")
        .apply(),
        {
            "op": "drop_view",
            "view": "active_users",
            "from": {"query": "SELECT id FROM users WHERE active"},
        },
    ),
    "set_comment": (
        lambda s: s.table("users")
        .comment_column("email", "where receipts go")
        .was("the login")
        .apply(),
        {
            "op": "set_comment",
            "table": "users",
            "column": "email",
            "comment": "where receipts go",
            "from": {"comment": "the login"},
        },
    ),
    "create_sequence": (
        lambda s: s.sequence("invoice_numbers").create(SequenceDef(start=1000, cache=20)).apply(),
        {"op": "create_sequence", "sequence": "invoice_numbers", "start": "1000", "cache": "20"},
    ),
    "drop_sequence": (
        lambda s: s.sequence("invoice_numbers")
        .drop()
        .was(SequenceDef(start=1000, cache=20))
        .apply(),
        {
            "op": "drop_sequence",
            "sequence": "invoice_numbers",
            "from": {"start": "1000", "cache": "20"},
        },
    ),
    "alter_sequence": (
        lambda s: s.sequence("invoice_numbers")
        .alter(SequenceDef(start=1000, increment=10, cache=20))
        .was(SequenceDef(start=1000, cache=20))
        .apply(),
        {
            "op": "alter_sequence",
            "sequence": "invoice_numbers",
            "set": {"start": "1000", "increment": "10", "cache": "20"},
            "from": {"start": "1000", "cache": "20"},
        },
    ),
    "create_extension": (
        lambda s: s.extension("hstore").create_version("1.4").apply(),
        {"op": "create_extension", "extension": "hstore", "version": "1.4"},
    ),
    "drop_extension": (
        lambda s: s.extension("pgcrypto").drop().was("1.3").apply(),
        {"op": "drop_extension", "extension": "pgcrypto", "from": {"version": "1.3"}},
    ),
    "raw": (
        lambda s: s.raw("postgres", "CREATE EXTENSION pgcrypto").apply(),
        {"op": "raw", "driver": "postgres", "sql": "CREATE EXTENSION pgcrypto"},
    ),
    "data_copy": (
        lambda s: s.table("users")
        .copy_into(
            "users_new",
            CopyColumn(from_="id", to="id"),
            CopyColumn(from_="name", to="full_name"),
        )
        .apply(),
        {
            "op": "data_copy",
            "from": "users",
            "to": "users_new",
            "columns": [{"from": "id", "to": "id"}, {"from": "name", "to": "full_name"}],
        },
    ),
    "data_backfill": (
        lambda s: s.table("users").backfill("plan", t.string(16), literal("free")).apply(),
        {
            "op": "data_backfill",
            "table": "users",
            "column": "plan",
            "type": "string(16)",
            "value": {"literal": "free"},
        },
    ),
    "data_transform": (
        lambda s: s.table("users").transform("email_key", t.string(255), "email", "lower").apply(),
        {
            "op": "data_transform",
            "table": "users",
            "column": "email_key",
            "type": "string(255)",
            "from": "email",
            "function": "lower",
        },
    ),
}


def _emit(chain) -> list:
    schema = RecordingSchema()
    chain(schema)
    return schema.emitted


class BuilderTest(unittest.TestCase):
    def test_covers_the_v1_operation_set_and_nothing_beyond(self) -> None:
        self.assertEqual(sorted(CHAINS.keys()), sorted(KINDS))

    def test_chain_and_literal_emit_identical_bytes(self) -> None:
        for kind, (chain, want) in CHAINS.items():
            with self.subTest(kind=kind):
                emitted = _emit(chain)
                self.assertEqual(len(emitted), 1)
                self.assertEqual(encode(emitted[0]), canonical(want))

    def test_an_unqualified_column_is_not_null_in_both_places(self) -> None:
        added = _emit(CHAINS["add_column"][0])
        self.assertIn('"nullable":false', encode(added[0]))

        created = _emit(
            lambda s: s.create_table("people").column("email", t.string(255)).apply()
        )
        self.assertIn('"nullable":false', encode(created[0]))

    def test_a_new_table_states_its_key_inline(self) -> None:
        schema = RecordingSchema()
        schema.create_table("users").column("id", t.uuid()).primary_key("id").apply()
        schema.table("people").add_primary_key("pk_people", "id").apply()

        self.assertEqual([op.op for op in schema.emitted], ["create_table", "add_primary_key"])
        self.assertIn('"primary_key":["id"]', encode(schema.emitted[0]))

    def test_a_rename_moves_the_name_every_later_change_uses(self) -> None:
        schema = RecordingSchema()
        schema.table("users").rename_to("people").add_index("idx_people_email", "email").apply()

        self.assertEqual(
            documents(schema),
            [
                canonical({"op": "rename_table", "from": "users", "to": "people"}),
                canonical(
                    {
                        "op": "add_index",
                        "table": "people",
                        "name": "idx_people_email",
                        "columns": ["email"],
                    }
                ),
            ],
        )

    def test_a_change_builder_promotes_its_chain(self) -> None:
        schema = RecordingSchema()
        table = schema.table("users")
        table.add_column("email", t.string(255)).null().add_column(
            "nickname", t.text()
        ).not_null().apply()

        self.assertEqual(len(schema.emitted), 2)
        self.assertIn('"nullable":true', encode(schema.emitted[0]))
        self.assertIn('"nullable":false', encode(schema.emitted[1]))

    def test_a_view_of_a_chain_modifies_its_own_change(self) -> None:
        schema = RecordingSchema()
        table = schema.table("users")
        first = table.add_column("email", t.string(255))
        table.add_column("nickname", t.text())
        first.null()
        table.apply()

        self.assertIn('"nullable":true', encode(schema.emitted[0]))
        self.assertIn('"nullable":false', encode(schema.emitted[1]))

    def test_alter_column_records_its_prior_state(self) -> None:
        schema = RecordingSchema()
        schema.table("users").alter_column("email").null().was_nullable(False).apply()
        self.assertEqual(
            encode(schema.emitted[0]),
            canonical(
                {
                    "op": "alter_column",
                    "table": "users",
                    "column": "email",
                    "nullable": True,
                    "from": {"nullable": False},
                }
            ),
        )
        self.assertIsInstance(ColumnState(), ColumnState)


if __name__ == "__main__":
    unittest.main()
