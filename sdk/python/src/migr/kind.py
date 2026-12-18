"""The operation vocabulary, spelled as docs/ir.md §7.1 spells it."""

from __future__ import annotations

from typing import Any

Kind = str
"""Kind names one operation in the IR vocabulary, spelled as docs/ir.md spells it."""

KINDS: tuple[str, ...] = (
    "create_table",
    "drop_table",
    "rename_table",
    "add_column",
    "drop_column",
    "rename_column",
    "alter_column",
    "add_index",
    "drop_index",
    "add_foreign_key",
    "drop_foreign_key",
    "add_unique",
    "drop_unique",
    "add_check",
    "drop_check",
    "add_primary_key",
    "drop_primary_key",
    "create_view",
    "drop_view",
    "set_comment",
    "create_sequence",
    "drop_sequence",
    "alter_sequence",
    "create_extension",
    "drop_extension",
    "raw",
    "data_copy",
    "data_backfill",
    "data_transform",
)
"""KINDS lists every operation in the order docs/ir.md §7.1 declares them."""

DATA_KINDS: tuple[str, ...] = ("data_copy", "data_backfill", "data_transform")
"""DATA_KINDS are the operations irVersion 2 added, every one of which writes rows rather than schema."""

VERSION4_KINDS: tuple[str, ...] = (
    "set_comment",
    "create_sequence",
    "drop_sequence",
    "alter_sequence",
    "create_extension",
    "drop_extension",
)
"""VERSION4_KINDS are the operations irVersion 4 added, each an object the earlier versions could not represent."""


def since(kind: Kind) -> int:
    """since returns the irVersion that first carries a kind, which an engine must state to read it."""
    if kind in VERSION4_KINDS:
        return 4

    return 2 if kind in DATA_KINDS else 1


def kinds() -> list[str]:
    """kinds returns every operation kind, in declaration order."""
    return list(KINDS)


def is_kind(value: Any) -> bool:
    """is_kind reports whether a value is one of the operations this IR version defines."""
    return value in KINDS
