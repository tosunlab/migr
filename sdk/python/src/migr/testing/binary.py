"""Where migr is, and why finding it is a failure rather than a skip.

Nothing in this SDK can compile an operation into SQL -- the drivers are the engine's -- so running a
migration against a real database means running the real binary. A helper that quietly skipped itself
when the binary was missing would report a pass it did not earn, which migr validate refuses to do too;
so this raises and names both rungs. found() is exported for a suite that would rather decide for itself.

MIGR_BIN set to something that is not an executable is an error and not a fall-through to PATH: whoever
set it meant it, and silently running a different binary is how a suite starts measuring something
nobody chose.
"""

from __future__ import annotations

import json
import os
from dataclasses import dataclass, field

BINARY_VAR = "MIGR_BIN"
"""BINARY_VAR is the environment variable naming which migr to run."""

BINARY_NAME = "migr"
"""BINARY_NAME is what the second rung looks for on PATH."""


class NoBinaryError(Exception):
    """NoBinaryError is a machine with no migr to run, which no project helper can work without."""

    name = "NoBinaryError"

    def __init__(self, message: str) -> None:
        super().__init__(f"no migr binary: {message}")


@dataclass
class Environment:
    """Environment is what the ladder reads, passed in so a test stages it without setting it."""

    named: str | None = None
    path: list[str] = field(default_factory=list)


def found(environment: Environment | None = None) -> str:
    """found reports where migr is, or raises saying why this machine has none, starting nothing."""
    environment = environment if environment is not None else ambient()

    if environment.named is not None:
        return _stated(environment.named)

    for directory in environment.path:
        candidate = os.path.join(directory, BINARY_NAME)

        if _runnable(candidate):
            return candidate

    raise NoBinaryError(f'{BINARY_VAR} names none, and {json.dumps(BINARY_NAME)} is not on PATH')


def ambient() -> Environment:
    """ambient reads the real environment, which is what found uses when a caller stages nothing."""
    return Environment(
        named=os.environ.get(BINARY_VAR),
        path=[entry for entry in os.environ.get("PATH", "").split(os.pathsep) if entry != ""],
    )


def _stated(named: str) -> str:
    """_stated reports the binary the variable names, a failure rather than a fallback when it is wrong."""
    if named == "":
        raise NoBinaryError(f"{BINARY_VAR} is set to nothing")

    if not os.path.exists(named):
        raise NoBinaryError(
            f"{BINARY_VAR} names {json.dumps(named)}, which is not there (no such file)"
        )

    if os.path.isdir(named) or not _runnable(named):
        raise NoBinaryError(f"{BINARY_VAR} names {json.dumps(named)}, which is not an executable")

    return named


def _runnable(path: str) -> bool:
    """_runnable reports whether a path is something this process may execute."""
    return os.path.isfile(path) and os.access(path, os.X_OK)
