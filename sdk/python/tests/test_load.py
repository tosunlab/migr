"""Every module here is written the way a Python migration arrives: a mapping of attributes, checked by
nothing. migration.ts states these rules in types; a Python migration meets only the ones stated here.
"""

import unittest

from migr.error import MigrationError
from migr.migration import Migration, Phase
from migr.load import Registry, from_module

FILE = "20260727T153000_add_accounts.py"


def refusal(namespace, file=FILE) -> MigrationError:
    """refusal reads a module the loader is expected to refuse, returning what it refused it with."""
    try:
        from_module(file, namespace)
    except MigrationError as thrown:
        return thrown

    raise AssertionError(f"{file} was read as a migration")


class LoadTest(unittest.TestCase):
    def test_parts_one_by_one(self) -> None:
        up = lambda s: None
        down = lambda s: None
        loaded = from_module(FILE, {"up": up, "down": down, "dependencies": ["20260726T090000"]})

        self.assertEqual(loaded.version, "20260727T153000")
        self.assertEqual(loaded.name, "add_accounts")
        self.assertEqual(loaded.file, FILE)
        self.assertIs(loaded.migration.up, up)
        self.assertIs(loaded.migration.down, down)
        self.assertEqual(loaded.migration.dependencies, ["20260726T090000"])

    def test_whole_migration_object(self) -> None:
        whole = Migration(up=lambda s: None, down=lambda s: None)
        loaded = from_module(FILE, {"migration": whole})

        self.assertIs(loaded.migration, whole)

    def test_both_styles_is_refused(self) -> None:
        refused = refusal({"migration": Migration(up=lambda s: None), "up": lambda s: None, "down": lambda s: None})

        self.assertEqual(refused.code, "ambiguous_module")
        self.assertRegex(str(refused), "up and down")

    def test_whole_object_wrong_type(self) -> None:
        refused = refusal({"migration": {"up": lambda s: None}})

        self.assertEqual(refused.code, "no_migration")

    def test_no_migration(self) -> None:
        refused = refusal({"helper": lambda: None})

        self.assertEqual(refused.code, "no_migration")
        self.assertRegex(str(refused), "define up on its own")

    def test_not_a_module(self) -> None:
        self.assertEqual(refusal("20260727T153000_add_accounts.py").code, "no_migration")
        self.assertEqual(refusal(None).code, "no_migration")

    def test_up_required_and_callable(self) -> None:
        self.assertRegex(str(refusal({"down": lambda s: None})), "defines no up")
        self.assertRegex(
            str(refusal({"up": "CREATE TABLE accounts"})),
            "up as a string, and up is a function",
        )

    def test_optional_member_uncallable(self) -> None:
        self.assertRegex(
            str(refusal({"up": lambda s: None, "down": "DROP TABLE accounts"})), "down as a string"
        )
        self.assertRegex(str(refusal({"up": lambda s: None, "validate": 1})), "validate as a number")

    def test_dependencies_are_declared(self) -> None:
        computed = refusal({"up": lambda s: None, "dependencies": lambda: ["20260726T090000"]})

        self.assertEqual(computed.code, "bad_member")
        self.assertRegex(str(computed), "never one it computes")

        self.assertEqual(refusal({"up": lambda s: None, "dependencies": [20260726090000]}).code, "bad_member")
        self.assertEqual(refusal({"up": lambda s: None, "dependencies": "20260726T090000"}).code, "bad_member")

    def test_phase(self) -> None:
        for phase in [
            {"name": "expand"},
            {"change": "users.email"},
            {"change": "", "name": "expand"},
            {"change": "users.email", "name": "swap", "after": "swap"},
            {"change": "users.email", "name": "swap", "after": 1},
            "users.email",
        ]:
            self.assertEqual(refusal({"up": lambda s: None, "phase": phase}).code, "bad_member", repr(phase))

        declared = {"change": "users.email", "name": "contract", "after": "swap"}
        migration = from_module(FILE, {"up": lambda s: None, "phase": declared}).migration

        self.assertEqual(migration.phase, Phase(change="users.email", name="contract", after="swap"))

    def test_online(self) -> None:
        for online in ["triggers", "", 1, {"strategy": "shadow_table"}]:
            self.assertEqual(refusal({"up": lambda s: None, "online": online}).code, "bad_member", repr(online))

        self.assertEqual(
            from_module(FILE, {"up": lambda s: None, "online": "shadow_table"}).migration.online,
            "shadow_table",
        )

    def test_replaces(self) -> None:
        for replaces in [
            "20260101T000000",
            [1],
            ["not-a-version"],
            ["20260101T000000", "20260101T000000"],
            ["20270101T000000"],
            ["20260727T153000"],
        ]:
            self.assertEqual(
                refusal({"up": lambda s: None, "replaces": replaces}).code, "bad_member", repr(replaces)
            )

        declared = ["20260101T000000", "20260102T000000"]

        self.assertEqual(
            from_module(FILE, {"up": lambda s: None, "replaces": declared}).migration.replaces, declared
        )

    def test_both_directions(self) -> None:
        refused = refusal({"up": lambda s: None, "down": lambda s: None, "irreversible": "the rows are gone"})

        self.assertEqual(refused.code, "both_directions")
        self.assertRegex(str(refused), "one or the other")

    def test_irreversible_reason(self) -> None:
        self.assertEqual(refusal({"up": lambda s: None, "irreversible": ""}).code, "no_reason")
        self.assertEqual(refusal({"up": lambda s: None, "irreversible": "   "}).code, "no_reason")
        self.assertEqual(refusal({"up": lambda s: None, "irreversible": True}).code, "bad_member")

        loaded = from_module(FILE, {"up": lambda s: None, "irreversible": "the rows are gone"})

        self.assertEqual(loaded.migration.irreversible, "the rows are gone")

    def test_malformed_name(self) -> None:
        self.assertEqual(refusal({"up": lambda s: None}, "add_accounts.py").code, "malformed_name")

    def test_whole_object_is_validated(self) -> None:
        f = lambda s: None

        self.assertEqual(
            refusal({"migration": Migration(up=f, down=f, irreversible="the rows are gone")}).code,
            "both_directions",
        )
        self.assertEqual(refusal({"migration": Migration(up=f, dependencies="nope")}).code, "bad_member")
        self.assertEqual(refusal({"migration": Migration(up=f, online="bogus")}).code, "bad_member")
        self.assertEqual(refusal({"migration": Migration(up=f, replaces=["x"])}).code, "bad_member")
        self.assertEqual(refusal({"migration": Migration(up=f, irreversible="  ")}).code, "no_reason")

        valid = Migration(up=f, dependencies=["20260101T000000"])
        self.assertEqual(from_module(FILE, {"migration": valid}).migration.dependencies, ["20260101T000000"])

    def test_phase_object_accepted(self) -> None:
        f = lambda s: None
        declared = Phase(change="users.email", name="contract", after="swap")

        self.assertEqual(from_module(FILE, {"up": f, "phase": declared}).migration.phase, declared)
        self.assertEqual(
            from_module(FILE, {"migration": Migration(up=f, phase=declared)}).migration.phase, declared
        )

    def test_blank_reason_uses_js_whitespace(self) -> None:
        f = lambda s: None

        self.assertEqual(refusal({"up": f, "irreversible": "\u00a0"}).code, "no_reason")
        self.assertEqual(
            from_module(FILE, {"up": f, "irreversible": "\x1c"}).migration.irreversible, "\x1c"
        )


class RegistryTest(unittest.TestCase):
    def test_version_order(self) -> None:
        registry = Registry()

        registry.add("20260727T153000_add_accounts.py", {"up": lambda s: None})
        registry.add("20260726T090000_add_users.py", {"up": lambda s: None})

        self.assertEqual([e.version for e in registry.all()], ["20260726T090000", "20260727T153000"])
        self.assertEqual(registry.lookup("20260726T090000").name, "add_users")
        self.assertIsNone(registry.lookup("20260101T000000"))

    def test_duplicate_names_both(self) -> None:
        registry = Registry()

        registry.add("20260727T153000_add_accounts.py", {"up": lambda s: None})
        registry.add("20260727T153000_add_users.py", {"up": lambda s: None})

        with self.assertRaisesRegex(MigrationError, "add_accounts.py and 20260727T153000_add_users.py both register"):
            registry.all()

    def test_every_problem_reported(self) -> None:
        registry = Registry()

        registry.add("add_accounts.py", {"up": lambda s: None})
        registry.add("20260727T153000_add_users.py", {"down": lambda s: None})
        registry.add("20260728T153000_add_teams.py", {"up": lambda s: None})

        try:
            registry.all()
            self.fail("a registry with two unreadable modules reported neither")
        except ExceptionGroup as thrown:
            self.assertEqual(len(thrown.exceptions), 2)
            self.assertRegex(str(thrown), "is not <YYYYMMDDThhmmss>")
            self.assertRegex(str(thrown), "defines no up")

    def test_one_problem_is_itself(self) -> None:
        registry = Registry()

        registry.add("20260727T153000_add_users.py", {"down": lambda s: None})

        with self.assertRaises(MigrationError):
            registry.all()


if __name__ == "__main__":
    unittest.main()
