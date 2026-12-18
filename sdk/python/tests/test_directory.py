"""The done-when, made mechanical: a .py migration loads, and a directory reports everything wrong with
it at once, in name order, once each. A migration written, committed, and quietly ignored is the mistake
this strictness is spent on.
"""

import json
import os
import tempfile
import unittest

from migr.directory import from_directory
from migr.schema import Call, new_schema
from migr.session import Signal

TABLE = (
    '{"op":"create_table","table":"accounts",'
    '"columns":[{"name":"email","type":"string(255)","nullable":false}]}'
)

MIGRATION = (
    "from migr.type import t\n"
    "\n"
    "def up(s):\n"
    '    s.create_table("accounts").column("email", t.string(255)).apply()\n'
)


def project(files: dict[str, str]) -> tempfile.TemporaryDirectory:
    """project writes one temporary project and returns its handle; its migrations dir is <root>/migrations."""
    root = tempfile.TemporaryDirectory(prefix="migr-directory-")

    for path, contents in files.items():
        full = os.path.join(root.name, path)
        os.makedirs(os.path.dirname(full), exist_ok=True)
        with open(full, "w", encoding="utf-8") as handle:
            handle.write(contents)

    os.makedirs(os.path.join(root.name, "migrations"), exist_ok=True)

    return root


def emitted(entry) -> list:
    """emitted runs one loaded migration's up through a recording host and returns what it emitted."""
    operations: list = []

    class Host:
        def call(self, method, params, signal):
            assert method == "host.schema.apply"
            sent = params["operations"]
            operations.extend(sent)
            return {"recorded": len(sent)}

        def notify(self, method, params):
            pass

    window = new_schema(
        Call(migration=entry.version, direction="up", mode="apply", signal=Signal()), Host()
    )
    entry.migration.up(window)
    window.seal()

    return operations


def refused(dir: str) -> list[str]:
    """refused loads a directory expected to hold problems, returning each in the order reported."""
    registry = from_directory(dir)

    try:
        registry.all()
    except ExceptionGroup as thrown:
        return [str(problem) for problem in thrown.exceptions]
    except Exception as thrown:  # noqa: BLE001 - a single problem is reported as itself
        return [str(thrown)]

    raise AssertionError("the directory was read with no problem reported")


def migrations_of(root: tempfile.TemporaryDirectory) -> str:
    """migrations_of names the migrations directory one project holds."""
    return os.path.join(root.name, "migrations")


class DirectoryTest(unittest.TestCase):
    def test_py_migration_loads_and_emits(self) -> None:
        with project({"migrations/20260727T153000_add_accounts.py": MIGRATION}) as root:
            loaded = from_directory(os.path.join(root, "migrations"))
            entry = loaded.all()[0]

            self.assertEqual(entry.version, "20260727T153000")
            self.assertEqual(entry.file, "20260727T153000_add_accounts.py")
            self.assertEqual(json.dumps(emitted(entry)[0], separators=(",", ":")), TABLE)

    def test_parts_one_by_one(self) -> None:
        source = (
            "from migr.type import t\n"
            "dependencies = ['20260101T000000']\n"
            "def up(s):\n"
            '    s.create_table("accounts").column("email", t.string(255)).apply()\n'
        )

        with project({"migrations/20260727T153000_add_accounts.py": source}) as root:
            entry = from_directory(os.path.join(root, "migrations")).all()[0]

            self.assertEqual(entry.migration.dependencies, ["20260101T000000"])
            self.assertEqual(json.dumps(emitted(entry)[0], separators=(",", ":")), TABLE)

    def test_everything_wrong_at_once(self) -> None:
        files = {
            "migrations/README.md": "these are the migrations\n",
            "migrations/20260727T153000-add-accounts.py": "def up(s):\n    pass\n",
            "migrations/20260727T153100_add_teams.py": "raise RuntimeError('this module cannot be loaded')\n",
            "migrations/20260727T153200_add_users.py": "def up(s):\n    pass\n",
            "migrations/20260727T153200_add_people.py": "def up(s):\n    pass\n",
            "migrations/archive/20260101T000000_old.py": "def up(s):\n    pass\n",
        }

        with project(files) as root:
            reported = refused(os.path.join(root, "migrations"))

        self.assertEqual(len(reported), 5, f"reported {len(reported)}: {' | '.join(reported)}")
        self.assertRegex(reported[0], r"20260727T153000-add-accounts\.py is not")
        self.assertRegex(reported[1], r"20260727T153100_add_teams\.py could not be loaded")
        self.assertRegex(reported[2], r"both register version 20260727T153200")
        self.assertRegex(reported[3], r"README\.md is not")
        self.assertRegex(reported[4], r"archive is a directory")

    def test_another_language_skipped_readme_refused(self) -> None:
        files = {
            "migrations/20260727T153000_add_accounts.py": "def up(s):\n    pass\n",
            "migrations/20260727T153100_add_teams.go": "package migrations\n",
            "migrations/20260727T153200_add_users.ts": "export async function up() {}\n",
            "migrations/README.md": "these are the migrations\n",
        }

        with project(files) as root:
            reported = refused(os.path.join(root, "migrations"))

        self.assertEqual(len(reported), 1, f"reported {len(reported)}: {' | '.join(reported)}")
        self.assertRegex(reported[0], r"README\.md is not")

    def test_only_other_language(self) -> None:
        with project({"migrations/20260727T153000_add_accounts.go": "package migrations\n"}) as root:
            loaded = from_directory(os.path.join(root, "migrations"))

        self.assertEqual(loaded.all(), [])

    def test_dotfile_and_underscore_skipped(self) -> None:
        files = {
            "migrations/.DS_Store": "",
            "migrations/_helper.py": "x = 1\n",
            "migrations/20260727T153000_add_accounts.py": "def up(s):\n    pass\n",
        }

        with project(files) as root:
            loaded = from_directory(os.path.join(root, "migrations"))

        self.assertEqual(len(loaded.all()), 1)

    def test_empty_directory(self) -> None:
        with project({}) as root:
            loaded = from_directory(os.path.join(root, "migrations"))

        self.assertEqual(loaded.all(), [])

    def test_schema_declarations_in_filename_order(self) -> None:
        files = {
            "migrations/members.py": "def declare(s):\n    pass\n",
            "migrations/accounts.py": "def declare(s):\n    pass\n",
        }

        with project(files) as root:
            loaded = from_directory(os.path.join(root, "migrations"))

        self.assertEqual(loaded.all(), [])
        self.assertEqual([d.file for d in loaded.declarations()], ["accounts.py", "members.py"])

    def test_neither_migration_nor_declaration(self) -> None:
        with project({"migrations/notes.py": "note = 1\n"}) as root:
            reported = refused(os.path.join(root, "migrations"))

        self.assertEqual(len(reported), 1, f"reported {len(reported)}: {' | '.join(reported)}")
        self.assertRegex(reported[0], r"notes\.py is not")

    def test_relative_import_does_not_reach_the_sdk(self) -> None:
        with project({"migrations/20260727T153000_rel.py": "from . import helper\n\ndef up(s):\n    pass\n"}) as root:
            reported = refused(os.path.join(root, "migrations"))

        self.assertEqual(len(reported), 1, f"reported {len(reported)}: {' | '.join(reported)}")
        self.assertRegex(reported[0], r"could not be loaded")
        self.assertNotRegex(reported[0], r"from 'migr'")

    def test_directory_not_there(self) -> None:
        missing = os.path.join(tempfile.gettempdir(), "migr-directory-nothing-here-xyzzy")

        with self.assertRaisesRegex(RuntimeError, "could not be read"):
            from_directory(missing)


if __name__ == "__main__":
    unittest.main()
