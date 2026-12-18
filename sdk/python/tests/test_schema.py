"""The window's one hole: a chain built and never applied emits nothing, and a migration that reports
success having changed nothing is the failure docs/ir.md section 3.4 names -- so the window remembers
what it handed out. The synchronous API has no second hole: an apply raises where it is written.
"""

import unittest

from migr.error import OperationError
from migr.operation import AddIndex, Raw
from migr.schema import Call, new_schema
from migr.session import Signal
from migr.type import t


def opened(refuse=None):
    """opened returns a window over a sink, and the operations that sink was sent."""
    emitted: list = []

    class Host:
        def call(self, method, params, signal):
            if refuse is not None:
                refuse()

            operations = params["operations"]
            emitted.extend(operations)

            return {"recorded": len(operations)}

        def notify(self, method, params):
            pass

    schema = new_schema(
        Call(migration="20260727T153000", direction="up", mode="apply", signal=Signal()),
        Host(),
    )

    return schema, emitted


class SchemaTest(unittest.TestCase):
    def test_reports_its_call(self) -> None:
        schema, _ = opened()

        self.assertEqual(schema.migration, "20260727T153000")
        self.assertEqual(schema.direction, "up")
        self.assertEqual(schema.mode, "apply")
        self.assertFalse(schema.planning)

    def test_chain_never_applied_fails(self) -> None:
        schema, emitted = opened()

        schema.table("users").add_column("email", t.string(255))
        schema.view("active_users").create("SELECT 1")

        with self.assertRaisesRegex(OperationError, "changes were built and never applied"):
            schema.seal()
        self.assertEqual(emitted, [])

    def test_report_counts_and_names_object(self) -> None:
        schema, _ = opened()

        schema.table("users").add_index("idx_a", "a").add_index("idx_b", "b")

        with self.assertRaisesRegex(OperationError, 'to table "users"'):
            schema.seal()

    def test_empty_chain_is_not_a_false_alarm(self) -> None:
        schema, _ = opened()

        schema.table("users")
        schema.view("active_users")

        self.assertEqual(schema.seal(), 0)

    def test_applying_twice_does_not_emit_twice(self) -> None:
        schema, emitted = opened()
        table = schema.table("users")

        table.add_index("idx_users_email", "email").apply()
        table.apply()

        self.assertEqual(len(emitted), 1)
        self.assertEqual(schema.seal(), 1)

    def test_refused_operation_names_which(self) -> None:
        schema, emitted = opened()

        with self.assertRaisesRegex(OperationError, r"invalid operation 2 \(add_index\): name is required"):
            schema.apply(
                Raw(driver="postgres", sql="SELECT 1"),
                AddIndex(table="users", name="", columns=["email"]),
            )

        self.assertEqual(emitted, [])

    def test_empty_apply(self) -> None:
        schema, emitted = opened()

        schema.apply()

        self.assertEqual(emitted, [])
        self.assertEqual(schema.seal(), 0)

    def test_callback_after_end_is_refused(self) -> None:
        schema, _ = opened()

        schema.seal()

        with self.assertRaises(OperationError):
            schema.apply(Raw(driver="postgres", sql="SELECT 1"))

    def test_unapplied_message_does_not_ascii_escape(self) -> None:
        schema, _ = opened()

        schema.table("caf\u00e9").add_column("x", t.string(1))

        with self.assertRaises(OperationError) as caught:
            schema.seal()

        self.assertIn("caf\u00e9", str(caught.exception))
        self.assertNotIn("caf\\u00e9", str(caught.exception))

    def test_count_is_what_it_emitted(self) -> None:
        schema, _ = opened()

        schema.apply(
            Raw(driver="postgres", sql="SELECT 1"),
            Raw(driver="postgres", sql="SELECT 2"),
        )
        schema.table("users").add_index("idx_users_email", "email").apply()

        self.assertEqual(schema.seal(), 3)


if __name__ == "__main__":
    unittest.main()
