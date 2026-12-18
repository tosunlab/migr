"""Reading a directory of migration files as the registry a session serves from.

This is the half load.py deliberately does not have. It imports paths, which makes it the one module
here that cannot be exercised without a filesystem -- and keeping it separate is what lets every rule
about a module's attributes be tested with no import, no process, and no toolchain.

The rules it applies to the directory are the engine's own (CLAUDE.md section 9): discovery is flat, a
dotfile is exempt, and a file the grammar refuses fails rather than being skipped. Python adds a second
exemption, as narrow: a name that begins with an underscore (__init__.py, __pycache__) is Python's own
bookkeeping, not a migration. A migration that was written, committed, and quietly ignored is the
expensive mistake; a README failing loudly is by a wide margin the cheap one.

One directory may hold two languages, so a file whose name is a well-formed migration in an extension
this runtime does not load belongs to another runtime and is skipped. A README is not that -- it is
refused. Every refusal joins the registry instead of ending the walk, so migration.discover reports
everything wrong with a directory at once rather than the first thing.

Modules are imported with importlib.util.spec_from_file_location under a private name, never by adding
the directory to sys.path.
"""

from __future__ import annotations

import importlib.util
import itertools
import os
import sys
from types import ModuleType
from typing import Any

from .error import MigrationError
from .load import NAMED, WHOLE, Registry
from .name import EXTENSIONS, foreign, parse_name

_DOT = "."
_UNDERSCORE = "_"
_counter = itertools.count()


def from_directory(dir: str) -> Registry:
    """from_directory reads one migrations directory, importing every file that is a migration."""
    at = os.path.abspath(dir)
    registry = Registry()

    for entry in _entries(at):
        _considered(registry, at, entry)

    return registry


def _entries(at: str) -> list[os.DirEntry[str]]:
    """_entries reads the directory once, in name order, so a report never depends on the filesystem."""
    try:
        with os.scandir(at) as scan:
            found = list(scan)
    except OSError as thrown:
        raise RuntimeError(f"the migrations directory {at} could not be read") from thrown

    return sorted(found, key=lambda entry: entry.name)


def _considered(registry: Registry, at: str, entry: os.DirEntry[str]) -> None:
    """_considered records what one directory entry is, or records why it is not a migration at all."""
    name = entry.name

    if name.startswith(_DOT) or name.startswith(_UNDERSCORE):
        return

    if entry.is_dir():
        registry.refuse(
            MigrationError(
                "malformed_name",
                name,
                f"{name} is a directory, and a migrations directory holds migrations and nothing else",
            )
        )

        return

    if foreign(name):
        return

    path = os.path.join(at, name)
    malformed = _refused_name(name)

    if malformed is not None:
        _declared(registry, path, name, malformed)

        return

    _imported(registry, path, name)


def _refused_name(file: str) -> BaseException | None:
    """_refused_name returns why a filename is not a migration, or None when the grammar accepts it."""
    try:
        parse_name(file)
    except Exception as thrown:  # noqa: BLE001 - reported, not raised
        return thrown

    return None


def _declared(
    registry: Registry, path: str, file: str, malformed: BaseException
) -> None:
    """_declared reads a file that is not a migration as a schema declaration, or refuses it as it was."""
    if not _loadable(file):
        registry.refuse(malformed)

        return

    module = _load(registry, path, file)

    if module is None:
        return

    declare = getattr(module, "declare", None)

    if callable(declare):
        registry.declare(file, declare)

        return

    registry.refuse(malformed)


def _loadable(file: str) -> bool:
    """_loadable reports whether a filename ends in an extension this runtime can import."""
    dot = file.rfind(".")

    return dot > 0 and file[dot:] in EXTENSIONS


def _imported(registry: Registry, path: str, file: str) -> None:
    """_imported loads one migration file and hands the registry what it exported."""
    module = _load(registry, path, file)

    if module is None:
        return

    registry.add(file, _namespace_of(module))


def _load(registry: Registry, path: str, file: str) -> ModuleType | None:
    """_load imports one file, recording the reason it could not be loaded rather than raising."""
    name = f"_migr_migration_{next(_counter)}"

    try:
        spec = importlib.util.spec_from_file_location(name, path)

        if spec is None or spec.loader is None:
            raise ImportError(f"no loader for {path}")

        module = importlib.util.module_from_spec(spec)
        sys.modules[name] = module

        try:
            spec.loader.exec_module(module)
        except BaseException:
            sys.modules.pop(name, None)
            raise

        return module
    except Exception as thrown:  # noqa: BLE001 - reported, not raised
        registry.refuse(
            MigrationError(
                "not_loadable", file, f"{file} could not be loaded: {_describe(thrown)}"
            )
        )

        return None


def _namespace_of(module: ModuleType) -> dict[str, Any]:
    """_namespace_of reads the recognised names off a module, ignoring everything a module imports."""
    recognised = (*NAMED, WHOLE)

    return {name: getattr(module, name) for name in recognised if hasattr(module, name)}


def _describe(thrown: BaseException) -> str:
    """_describe renders what was thrown as the sentence a refusal carries."""
    return str(thrown)
