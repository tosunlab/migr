"""The migration contract: one required member, and each optional part on its own."""

import unittest

from migr.migration import authored, check, declared, define_migration, dependencies, Migration
from migr.schema import Call, new_schema
from migr.session import Signal


def _schema():
    """_schema builds the window a migration acts through, over a host that answers no callback."""
    return new_schema(
        Call(migration="20260727T153000", direction="up", mode="apply", signal=Signal()),
        _RefusingHost(),
    )


class _RefusingHost:
    def call(self, method, params, signal):
        raise AssertionError("this window answers no callback")

    def notify(self, method, params):
        pass


class MigrationTest(unittest.TestCase):
    def test_up_is_handed_the_schema(self) -> None:
        seen = ""

        def up(s):
            nonlocal seen
            seen = s.migration

        m = define_migration(Migration(up=up))
        m.up(_schema())

        self.assertEqual(seen, "20260727T153000")

    def test_define_migration_returns_the_migration(self) -> None:
        written = Migration(up=lambda s: None)

        self.assertIs(define_migration(written), written)

    def test_authored_down(self) -> None:
        down = lambda s: None
        m = Migration(up=lambda s: None, down=down)

        self.assertIs(authored(m), down)
        self.assertIsNone(declared(m))

    def test_declared_irreversible(self) -> None:
        m = Migration(up=lambda s: None, irreversible="the rows are gone; restore from a backup")

        self.assertIsNone(authored(m))
        self.assertEqual(declared(m), "the rows are gone; restore from a backup")

    def test_derived(self) -> None:
        m = Migration(up=lambda s: None)

        self.assertIsNone(authored(m))
        self.assertIsNone(declared(m))

    def test_dependencies_default_is_empty(self) -> None:
        self.assertEqual(dependencies(Migration(up=lambda s: None)), [])
        self.assertEqual(
            dependencies(Migration(up=lambda s: None, dependencies=["20260727T153000"])),
            ["20260727T153000"],
        )

    def test_check_with_no_validate_passes(self) -> None:
        check(Migration(up=lambda s: None))

    def test_check_that_fails(self) -> None:
        def validate():
            raise RuntimeError("this migration needs the accounts table")

        with self.assertRaisesRegex(RuntimeError, "needs the accounts table"):
            check(Migration(up=lambda s: None, validate=validate))


if __name__ == "__main__":
    unittest.main()
