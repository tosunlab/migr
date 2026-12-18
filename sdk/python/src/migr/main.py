"""The program migr runs as migr-runtime-python.

docs/protocol.md section 9 specifies no command-line contract and says a runtime must not depend on
argv, so nothing here reads any. What it is told arrives in initialize: migrations.dir, absolute, and a
working directory that is the project root rather than that directory.
"""

from __future__ import annotations

import sys

from .directory import from_directory
from .load import Registry
from .session import run
from .wire.payload import InitializeParams


def main() -> int:
    """main serves this process as a migr runtime, and returns the status it should exit with."""
    return run(load=_opened)


def entry() -> None:
    """entry is the console-script wrapper, which runs the runtime and exits with its status."""
    sys.exit(main())


def _opened(project: InitializeParams) -> Registry:
    """_opened reads the project the handshake described, which is one directory of migration files."""
    return from_directory(project.migrations.dir)
