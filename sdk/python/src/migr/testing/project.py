"""A throwaway database, and one place the config cannot be put.

The config has to live inside the project rather than in a temporary directory somewhere, and that is
measured rather than tidy: docs/protocol.md section 9 makes the directory holding migr.yaml the
runtime's working directory, and the Python adapter looks for the project's .venv beside it. A config
in /tmp therefore fails before a migration is ever loaded.

So it goes under <project>/.migr/, which is the directory migr already owns inside a project and which
ignores itself from the inside with a .gitignore holding "*". The database goes in a temporary
directory of its own, and remove() takes both away. The project's own .venv is created beside the
config and carries the running migr package on its path, so the binary's `<root>/.venv/bin/python -m
migr` imports the SDK under test whether it runs from the source tree or an installed wheel.

Every command is subprocess.run, so nothing is left running for a test to clean up after.
"""

from __future__ import annotations

import dataclasses
import json
import os
import pathlib
import shutil
import subprocess
import sys
import tempfile
from dataclasses import dataclass, field
from typing import Any

from ..version import LANGUAGE
from .binary import found


def _pick(cls: type, d: dict[str, Any]) -> dict[str, Any]:
    """_pick keeps only the members a dataclass declares, so a richer --json document still parses."""
    names = {entry.name for entry in dataclasses.fields(cls)}

    return {key: value for key, value in d.items() if key in names}


CACHE_DIR = ".migr"
"""CACHE_DIR is the directory migr already owns inside a project, which ignores itself."""

_LOCK_TIMEOUT = "5s"
_EXIT_VALIDATION = 2


@dataclass
class Options:
    """Options is the throwaway a migration is run against: a database removed with the project."""

    dir: str
    language: str | None = None
    driver: str | None = None
    dsn: str | None = None
    history: str | None = None
    destructive: list[str] | None = None
    config: str | None = None
    binary: str | None = None


@dataclass(frozen=True)
class Applied:
    """Applied is one migration an invocation performed, and what it cost."""

    ordinal: int
    version: str
    file: str
    statements: int


@dataclass(frozen=True)
class Skipped:
    """Skipped is one migration an invocation did not act on, and the state it was left in."""

    version: str
    state: str
    file: str | None = None


@dataclass(frozen=True)
class Run:
    """Run is what one migr up or migr down did."""

    database: str
    direction: str
    runs: list[Applied]
    batch: int | None = None
    skipped: list[Skipped] = field(default_factory=list)

    @classmethod
    def from_json(cls, d: dict[str, Any]) -> "Run":
        return cls(
            database=d["database"],
            direction=d["direction"],
            runs=[Applied(**_pick(Applied, entry)) for entry in d.get("runs", [])],
            batch=d.get("batch"),
            skipped=[Skipped(**_pick(Skipped, entry)) for entry in d.get("skipped", [])],
        )


@dataclass(frozen=True)
class Finding:
    """Finding is one problem or warning a validation run reported."""

    version: str
    file: str
    check: str
    direction: str
    detail: str
    rule: str | None = None
    operation: int | None = None
    kind: str | None = None


@dataclass(frozen=True)
class Unchecked:
    """Unchecked is one half of one migration a run could not judge, and what stopped it."""

    version: str
    file: str
    direction: str
    reason: str
    operation: int | None = None
    kind: str | None = None


@dataclass(frozen=True)
class Report:
    """Report is what migr validate found, which is its product rather than its failure."""

    driver: str
    connected: bool
    language: str
    migrations: int
    problems: list[Finding]
    warnings: list[Finding] = field(default_factory=list)
    unchecked: list[Unchecked] = field(default_factory=list)

    @classmethod
    def from_json(cls, d: dict[str, Any]) -> "Report":
        return cls(
            driver=d["driver"],
            connected=d["connected"],
            language=d["language"],
            migrations=d["migrations"],
            problems=[_finding(entry) for entry in d.get("problems") or []],
            warnings=[_finding(entry) for entry in d.get("warnings") or []],
            unchecked=[_unchecked(entry) for entry in d.get("unchecked") or []],
        )


@dataclass(frozen=True)
class Counts:
    """Counts is how many migrations are in each of the five states."""

    applied: int
    dirty: int
    drifted: int
    missing: int
    pending: int


@dataclass(frozen=True)
class Entry:
    """Entry is one migration migr status printed a row for."""

    version: str
    state: str
    file: str | None = None


@dataclass(frozen=True)
class Status:
    """Status is what migr status reported, which takes no migration lock and promises no action."""

    history_table: bool
    files: int
    order: str
    statuses: list[Entry]
    counts: Counts

    @classmethod
    def from_json(cls, d: dict[str, Any]) -> "Status":
        return cls(
            history_table=d["history_table"],
            files=d["files"],
            order=d["order"],
            statuses=[Entry(**_pick(Entry, entry)) for entry in d.get("statuses", [])],
            counts=Counts(**_pick(Counts, d["counts"])),
        )


@dataclass(frozen=True)
class Failure:
    """Failure is what migr reported when a command failed, which --json makes one document."""

    code: int
    error: str
    next: str | None = None


def _finding(d: dict[str, Any]) -> Finding:
    return Finding(**_pick(Finding, d))


def _unchecked(d: dict[str, Any]) -> Unchecked:
    return Unchecked(**_pick(Unchecked, d))


class Project:
    """Project is a staged project with a database of its own, and the commands run against it."""

    def __init__(self, config: str, dsn: str, binary: str, home: str, scratch: str) -> None:
        self.config = config
        self.dsn = dsn
        self._binary = binary
        self._home = home
        self._scratch = scratch

    def up(self, *args: str) -> Run:
        """up applies this project's migrations, raising with what migr reported if it could not."""
        return Run.from_json(self._into(["up", *args]))

    def down(self, *args: str) -> Run:
        """down rolls them back, raising with what migr reported if it could not."""
        return Run.from_json(self._into(["down", *args]))

    def validate(self, *args: str) -> Report:
        """validate reports what the checks found, problems being its product and not a failure."""
        out, stderr, code = self._run(["validate", *args])

        return Report.from_json(
            json.loads(_document(["validate", *args], out, stderr, code, _EXIT_VALIDATION))
        )

    def status(self, *args: str) -> Status:
        """status reports what this database holds."""
        return Status.from_json(self._into(["status", *args]))

    def output(self, *args: str) -> str:
        """output runs any command and returns the document it printed, for one this helper does not type."""
        return self._printed(list(args))

    def refused(self, *args: str) -> Failure:
        """refused runs a command expecting it to fail, and reports the failure migr wrote on stderr."""
        out, stderr, code = self._run(list(args))

        if code == 0:
            raise RuntimeError(
                f"migr {' '.join(args)} succeeded, and this case is about how it fails"
            )

        lines = stderr.strip().split("\n")

        try:
            return Failure(**_pick(Failure, json.loads(lines[-1])))
        except (ValueError, IndexError) as thrown:
            raise RuntimeError(
                f"migr {' '.join(args)} exited {code} and wrote no failure document: {stderr.strip()}"
            ) from thrown

    def round_trip(self) -> None:
        """round_trip applies and rolls back twice, which is what says a rollback left nothing behind."""
        first = Run.from_json(self._into(["up"]))
        self._into(["down"])
        again = Run.from_json(self._into(["up"]))
        self._into(["down"])

        if len(again.runs) != len(first.runs):
            raise RuntimeError(
                f"the first up applied {len(first.runs)} migrations and the second applied "
                f"{len(again.runs)}, so the rollback between them did not leave the database "
                "where the first up found it"
            )

        left = Status.from_json(self._into(["status"])).counts.applied

        if left != 0:
            raise RuntimeError(f"{left} migrations are still applied after the second rollback")

    def remove(self) -> None:
        """remove deletes the config and the database, which a test calls in a finally."""
        shutil.rmtree(self._home, ignore_errors=True)
        shutil.rmtree(self._scratch, ignore_errors=True)

    def _into(self, args: list[str]) -> dict[str, Any]:
        return json.loads(self._printed(args))

    def _printed(self, args: list[str]) -> str:
        out, stderr, code = self._run(args)

        return _document(args, out, stderr, code, 0)

    def _run(self, args: list[str]) -> tuple[str, str, int]:
        return _run(self._binary, self.config, args)


def project(options: Options) -> Project:
    """project stages a project over a database of its own, and returns what runs against it."""
    directory = _absolute(options.dir)
    home = _inside(directory)
    scratch = tempfile.mkdtemp(prefix="migr-test-")
    dsn = _target(options, scratch)
    binary = options.binary if options.binary is not None else found()
    config = os.path.join(home, "migr.yaml")

    with open(config, "w", encoding="utf-8") as handle:
        handle.write(render(options, directory, dsn, table(options, home)))

    _link_runtime(home)

    return Project(config=config, dsn=dsn, binary=binary, home=home, scratch=scratch)


def render(options: Options, dir: str, dsn: str, history: str) -> str:
    """render builds the whole migr.yaml, or returns the one a project supplied instead of the fields."""
    if options.config is not None:
        return options.config

    body = (
        "version: 1\n"
        "migrations:\n"
        f"  dir: {json.dumps(dir)}\n"
        f"  language: {json.dumps(options.language or LANGUAGE)}\n"
        "databases:\n"
        "  default:\n"
        f"    driver: {json.dumps(options.driver or 'sqlite')}\n"
        f"    dsn: {json.dumps(dsn)}\n"
        "history:\n"
        f"  table: {json.dumps(history)}\n"
        "lock:\n"
        f"  timeout: {_LOCK_TIMEOUT}\n"
    )

    return body + _permitted(options.destructive or [])


def table(options: Options, home: str) -> str:
    """table reports which history table the runs go in, one per project rather than per file."""
    if options.history is not None:
        return options.history

    at = home.rfind("test-")

    return f"migr_{_identifier(home[at:] if at >= 0 else home)}"


def _permitted(kinds: list[str]) -> str:
    """_permitted renders which kinds this project lets a migration destroy, which migr up reads."""
    if not kinds:
        return ""

    rendered = ", ".join(json.dumps(kind) for kind in kinds)

    return f"validation:\n  allow_destructive: [{rendered}]\n"


def _target(options: Options, scratch: str) -> str:
    """_target reports how the database is reached, which is a file of this project's own by default."""
    if (options.dsn is None) != (options.driver is None):
        raise RuntimeError(
            "a project naming its own driver names its own dsn too, and the other way round"
        )

    return options.dsn if options.dsn is not None else os.path.join(scratch, "throwaway.db")


def _identifier(name: str) -> str:
    """_identifier renders something every engine accepts as a table name."""
    return "".join(c if c.isalnum() else "_" for c in name.lower())


def _absolute(directory: str) -> str:
    """_absolute resolves the migrations directory, which the config names absolutely for section 9's reason."""
    if directory == "":
        raise RuntimeError("a project names the directory its migrations are in")

    resolved = os.path.abspath(directory)

    if not os.path.exists(resolved):
        raise RuntimeError(f"{json.dumps(resolved)} is not a directory migrations can be staged from")

    return resolved


def _inside(directory: str) -> str:
    """_inside makes the directory the throwaway config lives in, which has to be within the project."""
    base = os.path.join(os.path.dirname(directory), CACHE_DIR)

    os.makedirs(base, exist_ok=True)
    _ignore(base)

    return tempfile.mkdtemp(prefix="test-", dir=base)


def _ignore(base: str) -> None:
    """_ignore writes the self-ignore migr's own cache directory carries, where there is not one already."""
    path = os.path.join(base, ".gitignore")

    if not os.path.exists(path):
        with open(path, "w", encoding="utf-8") as handle:
            handle.write("*\n")


def _link_runtime(home: str) -> None:
    """_link_runtime builds the project's .venv and puts the running migr package on its path."""
    import migr

    venv_dir = os.path.join(home, ".venv")
    subprocess.run(
        [sys.executable, "-m", "venv", "--without-pip", venv_dir],
        check=True,
        capture_output=True,
    )

    interpreter = _venv_python(venv_dir)
    purelib = subprocess.run(
        [interpreter, "-c", "import sysconfig; print(sysconfig.get_path('purelib'))"],
        check=True,
        capture_output=True,
        text=True,
        encoding="utf-8",
    ).stdout.strip()

    src = str(pathlib.Path(migr.__file__).resolve().parent.parent)

    with open(os.path.join(purelib, "migr.pth"), "w", encoding="utf-8") as handle:
        handle.write(src + "\n")


def _venv_python(venv_dir: str) -> str:
    """_venv_python names the interpreter a virtual environment holds, which the binary runs."""
    if os.name == "nt":
        return os.path.join(venv_dir, "Scripts", "python.exe")

    return os.path.join(venv_dir, "bin", "python")


def _document(args: list[str], out: str, stderr: str, code: int, tolerated: int) -> str:
    """_document reports the one document a command printed, raising where migr printed none."""
    if code != 0 and code != tolerated:
        raise RuntimeError(f"migr {' '.join(args)} exited {code}: {stderr.strip()}")

    if out.strip() == "":
        raise RuntimeError(
            f"migr {' '.join(args)} exited {code} and printed no document: {stderr.strip()}"
        )

    return out


def _run(binary: str, config: str, args: list[str]) -> tuple[str, str, int]:
    """_run spawns one command against this project, and reports both streams and the status it left."""
    try:
        spawned = subprocess.run(
            [binary, "--config", config, "--json", *args],
            capture_output=True,
            text=True,
            encoding="utf-8",
        )
    except OSError as thrown:
        raise RuntimeError(f"running {binary}: {thrown}") from thrown

    return spawned.stdout, spawned.stderr, spawned.returncode
