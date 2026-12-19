"""A column, a default, and the two sets docs/ir.md closes.

Both sets are closed by §10.2, so accepting a fifth default function or a sixth referential action
emits a document the engine's decoder refuses. They are listed here as data as well as declared as
types, because test_spec.py reads the document and compares the two.
"""

from __future__ import annotations

from dataclasses import dataclass
from typing import Optional

from migr.type import Type

Fn = str
"""Fn names a default-producing function every driver maps to its own spelling."""

FUNCTIONS: tuple[str, ...] = (
    "current_timestamp",
    "current_date",
    "current_time",
    "uuid",
)
"""FUNCTIONS lists the four neutral default functions docs/ir.md §6.3 closes the set to."""

Action = str
"""Action is what a foreign key does when its referenced row changes."""

ACTIONS: tuple[str, ...] = (
    "no_action",
    "restrict",
    "cascade",
    "set_null",
    "set_default",
)
"""ACTIONS lists the five referential actions docs/ir.md §6.4 closes the set to."""

Storage = str
"""Storage is where a generated column's value is kept: with the row, or computed on every read."""

STORAGES: tuple[str, ...] = ("stored", "virtual")
"""STORAGES lists the two storages a generated column has, in the order docs/ir.md states them."""

Identity = str
"""Identity is how a column numbers itself: by_default keeps a value an insert gives, always refuses one."""

IDENTITIES: tuple[str, ...] = ("by_default", "always")
"""IDENTITIES lists the two identities a column can carry, in the order docs/ir.md states them."""


@dataclass
class Default:
    """Default is a column default: either a literal or a neutral function, never both."""

    literal: Optional[str] = None
    function: Optional[Fn] = None


@dataclass
class Generated:
    """Generated is how a column's value is computed: engine SQL, and where it is kept."""

    expression: str
    storage: Storage


@dataclass
class Column:
    """Column is one column of a table, named with a logical type rather than a native one."""

    name: str
    type: Type
    nullable: Optional[bool] = None
    default: Optional[Default] = None
    comment: Optional[str] = None
    generated: Optional[Generated] = None
    identity: Optional[Identity] = None


def literal(value: str) -> Default:
    """literal returns a default holding the given constant, which the IR always carries as a string."""
    if not isinstance(value, str):
        raise TypeError(f"a default literal is a string, not {type(value).__name__}")

    return Default(literal=value)


def call(fn: Fn) -> Default:
    """call returns a default produced by one of the four neutral functions."""
    return Default(function=fn)
