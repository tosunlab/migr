"""This SDK's copy of the migration filename grammar.

It is a copy on purpose: importing the engine's would make this package require the CLI module, which
is what a separate package exists to prevent. The grammar is frozen by every migration anybody has
written, so the duplication is the cheap kind. A module is a file, so the loader knows the path
before it knows the migration.
"""

from __future__ import annotations

import datetime
import json
import re
from dataclasses import dataclass
from typing import Optional

from migr.error import MigrationError

VERSION_SHAPE = "YYYYMMDDThhmmss"
"""VERSION_SHAPE is the reference shape of the timestamp a migration filename carries, for a message."""

SEPARATOR = "_"
"""SEPARATOR divides a migration's version from its name, and its name's own words from each other."""

EXTENSIONS: tuple[str, ...] = (".py",)
"""EXTENSIONS are the files this SDK loads, which are the ones the python runtime can execute."""

GRAMMAR = f"<{VERSION_SHAPE}>{SEPARATOR}<snake_case name>({'|'.join(EXTENSIONS)})"
"""GRAMMAR is the shape of every migration filename, as a diagnostic states it."""

_STAMP = re.compile(r"([0-9]{4})([0-9]{2})([0-9]{2})T([0-9]{2})([0-9]{2})([0-9]{2})")
"""_STAMP is the digits a version is made of, before it is checked against the calendar."""


@dataclass(frozen=True)
class Named:
    """Named is what a filename says about the migration it holds."""

    version: str
    name: str
    file: str


def parse_name(file: str) -> Named:
    """parse_name reads a migration filename, or reports what about it is not one."""
    extension = _extension_of(file)

    if extension not in EXTENSIONS:
        raise _malformed(file, f"it ends in {_describe_extension(extension)}")

    stem = file[: len(file) - len(extension)]
    cut = stem.find(SEPARATOR)

    if cut < 0:
        raise _malformed(file, f"it has no {SEPARATOR} separating a version from a name")

    version = stem[:cut]
    name = stem[cut + len(SEPARATOR) :]

    _check_version(file, version)
    _check_name(file, name)

    return Named(version=version, name=name, file=file)


def foreign(file: str) -> bool:
    """foreign reports a well-formed migration name whose extension belongs to another runtime."""
    extension = _extension_of(file)

    if extension == "" or extension in EXTENSIONS:
        return False

    try:
        parse_name(file[: len(file) - len(extension)] + EXTENSIONS[0])
    except MigrationError:
        return False

    return True


def _extension_of(file: str) -> str:
    """_extension_of returns what a filename ends in, which is empty when it ends in nothing."""
    dot = file.rfind(".")

    return "" if dot <= 0 else file[dot:]


def _describe_extension(extension: str) -> str:
    """_describe_extension renders what a filename ended in, saying so plainly when it ended in nothing."""
    return "no extension at all" if extension == "" else _quote(extension)


def _check_version(file: str, version: str) -> None:
    """_check_version reports a version that is not the UTC timestamp the grammar requires."""
    if version == "":
        raise _malformed(file, f"it has no version before its first {SEPARATOR}")

    stamp = _stamp_of(version)

    if stamp is None:
        raise _malformed(file, f"{_quote(version)} is not a {VERSION_SHAPE} UTC timestamp")

    if not _is_instant(stamp):
        raise _malformed(
            file, f"{_quote(version)} is shaped like {VERSION_SHAPE} but is not a UTC instant"
        )


def is_version(version: str) -> bool:
    """is_version reports whether a string is a well-formed YYYYMMDDThhmmss UTC instant."""
    stamp = _stamp_of(version)

    return stamp is not None and _is_instant(stamp)


def _stamp_of(version: str) -> Optional[tuple[int, int, int, int, int, int]]:
    """_stamp_of reads a version's six fields, or reports that it is not shaped like one."""
    parts = _STAMP.fullmatch(version)

    if parts is None:
        return None

    return (
        int(parts.group(1)),
        int(parts.group(2)),
        int(parts.group(3)),
        int(parts.group(4)),
        int(parts.group(5)),
        int(parts.group(6)),
    )


def _is_instant(stamp: tuple[int, int, int, int, int, int]) -> bool:
    """_is_instant reports whether six fields name a moment the calendar has, so 20260230 is refused."""
    year, month, day, hour, minute, second = stamp

    try:
        datetime.datetime(year, month, day, hour, minute, second, tzinfo=datetime.timezone.utc)
    except ValueError:
        return False

    return True


def _check_name(file: str, name: str) -> None:
    """_check_name reports a name that is not snake_case: lowercase words joined by single separators."""
    if name == "":
        raise _malformed(file, "it has no name after its version")

    for word in name.split(SEPARATOR):
        if word == "":
            raise _malformed(
                file, f"its name {_quote(name)} has a leading, trailing, or doubled {SEPARATOR}"
            )

        bad = _first_not_lower_alnum(word)

        if bad is not None:
            raise _malformed(
                file,
                f"its name {_quote(name)} carries {_quote(bad)}, and a name is lowercase letters and digits",
            )


def _first_not_lower_alnum(word: str) -> Optional[str]:
    """_first_not_lower_alnum returns the first character a snake_case word may not carry."""
    for character in word:
        if not re.fullmatch(r"[a-z0-9]", character):
            return character

    return None


def _malformed(file: str, why: str) -> MigrationError:
    """_malformed reports a filename the grammar refuses, naming the grammar it was held to."""
    return MigrationError("malformed_name", file, f"{file} is not {GRAMMAR}, because {why}")


def _quote(value: str) -> str:
    """_quote renders a value inside a message without letting it be mistaken for the message."""
    return json.dumps(value, ensure_ascii=False)
