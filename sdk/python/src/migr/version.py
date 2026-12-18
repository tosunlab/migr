"""The handshake constants, spelled as docs/protocol.md and migr.yaml spell them."""

from __future__ import annotations

import platform

# The version is written here rather than read from pyproject.toml because a running migration
# cannot read its own distribution metadata reliably; test_version.py holds the two level.

SDK_NAME = "migr"
"""SDK_NAME is the name this SDK reports in the handshake, which the engine logs."""

VERSION = "1.0.0a0"
"""VERSION is this package's own version, which the handshake reports as sdk.version."""

PROTOCOL_VERSION = 1
"""PROTOCOL_VERSION is the protocol version this SDK speaks, which docs/protocol.md specifies."""

PROTOCOL_VERSIONS: tuple[int, ...] = (PROTOCOL_VERSION,)
"""PROTOCOL_VERSIONS are every protocol version this SDK can be driven with, ascending."""

IR_VERSION = 4
"""IR_VERSION is the newest Operation IR version this SDK emits; an older engine still runs it."""

LANGUAGE = "python"
"""LANGUAGE is what the engine calls this runtime, spelled as migr.yaml spells migrations.language."""


def language_runtime() -> str:
    """language_runtime reports the Python runtime this migration is executed by, for the handshake."""
    return platform.python_version()
