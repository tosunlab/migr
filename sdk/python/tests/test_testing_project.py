"""A throwaway project driven through the real migr binary, against SQLite with Python migrations.

MIGR_BIN first, then this repository's bin/migr, then a build of this working tree. A migr that happened
to be on PATH is deliberately not a rung: it could be an old release, and a suite that measured it would
be measuring something nobody chose.
"""

import json
import os
import pathlib
import shutil
import stat
import subprocess
import tempfile
import unittest

from migr.version import LANGUAGE
from migr.testing import BINARY_VAR, CACHE_DIR, Options, Project, project, render, table

_REPO = pathlib.Path(__file__).resolve().parents[3]

ADD_ACCOUNTS = (
    "from migr import Column, TableDef, t\n"
    "\n"
    "def up(s):\n"
    '    s.create_table("accounts").column("id", t.int64()).column(\n'
    '        "email", t.string(255)\n'
    '    ).primary_key("id").apply()\n'
    "\n"
    "def down(s):\n"
    '    s.table("accounts").drop().was(\n'
    "        TableDef(\n"
    "            columns=[Column(name='id', type=t.int64()), Column(name='email', type=t.string(255))],\n"
    "            primary_key=['id'],\n"
    "        )\n"
    "    ).apply()\n"
)

ADD_TIER = (
    "from migr import t\n"
    "\n"
    "def up(s):\n"
    '    s.table("accounts").add_column("tier", t.int32()).null().apply()\n'
)

DROP_INDEX = (
    "from migr import t\n"
    "\n"
    "def up(s):\n"
    '    s.table("accounts").drop_index("idx_accounts_email").apply()\n'
)

THE_MIGRATIONS = [
    ("20260101T000000_add_accounts.py", ADD_ACCOUNTS),
    ("20260101T000100_add_tier.py", ADD_TIER),
]

DROPS_WITHOUT_RECORDING = ("20260101T000200_drop_index.py", DROP_INDEX)

_built: list[str] = []


def engine() -> str:
    """engine reports the migr every real case drives, building this repository's when none is named."""
    if _built:
        return _built[0]

    named = os.environ.get(BINARY_VAR)

    if named:
        _built.append(named)
        return named

    release = _REPO / "bin" / "migr"

    if release.exists():
        _built.append(str(release))
        return _built[0]

    into = os.path.join(tempfile.mkdtemp(prefix="migr-engine-"), "migr")
    subprocess.run(
        ["go", "build", "-o", into, "./cmd/migr"], cwd=_REPO, check=True, capture_output=True
    )
    _built.append(into)

    return into


def stage(*files: tuple[str, str]) -> str:
    """stage writes a project whose migrations directory holds the files given, and returns that directory."""
    root = tempfile.mkdtemp(prefix="migr-project-")
    directory = os.path.join(root, "migrations")
    os.makedirs(directory, exist_ok=True)

    for name, body in files:
        with open(os.path.join(directory, name), "w", encoding="utf-8") as handle:
            handle.write(body)

    return directory


def staged(*files: tuple[str, str]) -> tuple[Project, str]:
    """staged stages a project and hands back it and its migrations directory."""
    directory = stage(*(files if files else THE_MIGRATIONS))
    p = project(Options(dir=directory, binary=engine()))

    return p, directory


def remove(p: Project, directory: str) -> None:
    p.remove()
    shutil.rmtree(os.path.dirname(directory), ignore_errors=True)


def fake_engine(body: str) -> str:
    """fake_engine writes a stand-in migr running one shell line, for a case about this helper, not migr."""
    path = os.path.join(tempfile.mkdtemp(prefix="migr-fake-"), "migr")

    with open(path, "w", encoding="utf-8") as handle:
        handle.write(f"#!/bin/sh\n{body}\n")

    os.chmod(path, 0o700)

    return path


class ProjectRealBinaryTest(unittest.TestCase):
    def test_applies_and_rolls_back(self) -> None:
        p, directory = staged()
        try:
            applied = p.up()

            self.assertEqual(len(applied.runs), 2)
            self.assertEqual(applied.runs[0].file, THE_MIGRATIONS[0][0])
            self.assertGreater(applied.batch or 0, 0)
            self.assertEqual(p.status().counts.applied, 2)

            self.assertEqual(len(p.down().runs), 2)
            self.assertEqual(p.status().counts.applied, 0)
            self.assertEqual(p.status().counts.pending, 2)
        finally:
            remove(p, directory)

    def test_round_trip(self) -> None:
        p, directory = staged()
        try:
            p.round_trip()
        finally:
            remove(p, directory)

    def test_config_inside_project(self) -> None:
        p, directory = staged()
        try:
            self.assertEqual(
                os.path.dirname(os.path.dirname(p.config)),
                os.path.join(os.path.dirname(directory), CACHE_DIR),
            )

            body = pathlib.Path(p.config).read_text(encoding="utf-8")
            self.assertIn(f"dir: {json.dumps(directory)}", body)
            self.assertEqual(
                pathlib.Path(os.path.dirname(directory), CACHE_DIR, ".gitignore").read_text(
                    encoding="utf-8"
                ),
                "*\n",
            )
        finally:
            remove(p, directory)

        self.assertFalse(os.path.exists(p.config))

    def test_database_thrown_away(self) -> None:
        p, directory = staged()
        try:
            p.up()
            self.assertTrue(os.path.exists(p.dsn), f"the database was not created at {p.dsn}")
        finally:
            remove(p, directory)

        self.assertFalse(os.path.exists(p.dsn))

    def test_validate_reports(self) -> None:
        p, directory = staged()
        try:
            report = p.validate()

            self.assertEqual(report.problems, [])
            self.assertEqual(report.migrations, 2)
            self.assertFalse(report.connected)
            self.assertEqual([w.rule for w in report.warnings], ["missing-down"])
        finally:
            remove(p, directory)

    def test_validate_reports_unrevertible(self) -> None:
        p, directory = staged(THE_MIGRATIONS[0], DROPS_WITHOUT_RECORDING)
        try:
            report = p.validate()

            self.assertGreater(len(report.problems), 0)
            self.assertEqual(report.problems[0].check, "reverse")
            self.assertEqual(report.problems[0].version, "20260101T000200")
        finally:
            remove(p, directory)

    def test_failing_command_reported(self) -> None:
        p, directory = staged()
        try:
            failure = p.refused("down", "--to", "20990101T000000")

            self.assertEqual(failure.code, 1)
            self.assertRegex(failure.error, "does not carry that version")
        finally:
            remove(p, directory)

    def test_output_untyped_command(self) -> None:
        p, directory = staged()
        try:
            p.up()
            history = json.loads(p.output("history"))

            self.assertEqual(len(history["runs"]), 2)
            self.assertEqual(history["runs"][0]["runtime"], LANGUAGE)
        finally:
            remove(p, directory)


class ProjectHelperTest(unittest.TestCase):
    def test_command_built_with_config_and_json(self) -> None:
        directory = stage(*THE_MIGRATIONS)
        p = project(Options(dir=directory, binary=fake_engine('printf \'%s\' "$*"')))
        try:
            args = p.output("status").split(" ")
            self.assertEqual(args[:4], ["--config", p.config, "--json", "status"])
        finally:
            p.remove()
            shutil.rmtree(os.path.dirname(directory), ignore_errors=True)

    def test_blank_answer_is_never_a_report(self) -> None:
        directory = stage(*THE_MIGRATIONS)
        p = project(
            Options(
                dir=directory,
                binary=fake_engine("echo '{\"code\":2,\"error\":\"README.md is not a migration\"}' >&2; exit 2"),
            )
        )
        try:
            with self.assertRaises(RuntimeError) as caught:
                p.validate()
            message = str(caught.exception)
            self.assertIn("printed no document", message)
            self.assertIn("not a migration", message)
        finally:
            p.remove()
            shutil.rmtree(os.path.dirname(directory), ignore_errors=True)

    def test_exit_code_surfaced(self) -> None:
        directory = stage(*THE_MIGRATIONS)
        p = project(
            Options(
                dir=directory,
                binary=fake_engine("echo '{\"code\":4,\"error\":\"the checksum moved\"}' >&2; exit 4"),
            )
        )
        try:
            failure = p.refused("up")
            self.assertEqual(failure.code, 4)
            self.assertRegex(failure.error, "checksum moved")
        finally:
            p.remove()
            shutil.rmtree(os.path.dirname(directory), ignore_errors=True)

    def test_render_names_everything(self) -> None:
        rendered = render(
            Options(dir="/srv/app/migrations"), "/srv/app/migrations", "/tmp/app.db", "migr_case"
        )

        for want in [
            'dir: "/srv/app/migrations"',
            f'language: "{LANGUAGE}"',
            'driver: "sqlite"',
            'dsn: "/tmp/app.db"',
            'table: "migr_case"',
            "timeout: 5s",
        ]:
            self.assertIn(want, rendered)

        self.assertNotIn("validation:", rendered)

    def test_render_permits_destruction(self) -> None:
        rendered = render(
            Options(dir="/srv/app/migrations", destructive=["raw", "drop_table"]),
            "/srv/app/migrations",
            "/tmp/app.db",
            "migr_case",
        )

        self.assertIn('allow_destructive: ["raw", "drop_table"]', rendered)

    def test_config_supplied_whole(self) -> None:
        supplied = "version: 1\n# whatever the fields cannot describe\n"

        self.assertEqual(render(Options(dir="/a", config=supplied), "/a", "/b", "c"), supplied)

    def test_table_per_project(self) -> None:
        first = table(Options(dir="/a"), "/a/.migr/test-abc123")
        second = table(Options(dir="/a"), "/a/.migr/test-def456")

        self.assertNotEqual(first, second)
        self.assertRegex(first, r"^[a-z0-9_]+$")
        self.assertEqual(table(Options(dir="/a", history="named"), "/a/.migr/test-abc123"), "named")


if __name__ == "__main__":
    unittest.main()
