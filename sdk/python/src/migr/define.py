"""The recorded prior state an operation carries in `from`, per docs/ir.md §6.5.

Supplied, the operation inverts exactly; absent, it is irreversible with a reason (§8). Note that
`from` means two things in this format: a string in rename_table and rename_column, and one of these
objects everywhere else (§6.6). The two never appear on one operation, so op always determines which.
"""

from __future__ import annotations

from dataclasses import dataclass
from typing import List, Optional

from migr.column import Action, Column, Default
from migr.type import Type


@dataclass
class TableDef:
    """TableDef is the definition a dropped table had, enough to recreate it."""

    columns: List[Column]
    primary_key: Optional[List[str]] = None
    comment: Optional[str] = None


@dataclass
class ColumnsDef:
    """ColumnsDef is a bare column list: the definition of a unique constraint or primary key."""

    columns: List[str]


@dataclass
class IndexKey:
    """IndexKey is one part of an index's key: a column, or an expression in the engine's own SQL."""

    column: Optional[str] = None
    expression: Optional[str] = None


@dataclass
class IndexDef:
    """IndexDef is everything an index is besides its name: its key, the rows it covers, its uniqueness."""

    columns: Optional[List[str]] = None
    keys: Optional[List[IndexKey]] = None
    where: Optional[str] = None
    unique: Optional[bool] = None


@dataclass
class ForeignKeyDef:
    """ForeignKeyDef is the definition a dropped foreign key had."""

    columns: List[str]
    references_table: str
    references_columns: List[str]
    on_delete: Optional[Action] = None
    on_update: Optional[Action] = None


@dataclass
class CheckDef:
    """CheckDef is the expression a dropped check constraint carried."""

    expression: str


@dataclass
class ViewDef:
    """ViewDef is the query a view was defined by before it was dropped or replaced."""

    query: str


@dataclass
class CommentDef:
    """CommentDef is the comment a set_comment replaced, whose absent text means there was none."""

    comment: Optional[str] = None


@dataclass
class ExtensionDef:
    """ExtensionDef is what an extension is installed at, an absent version meaning the server's default."""

    version: Optional[str] = None


@dataclass
class SequenceDef:
    """SequenceDef is how a sequence counts, every absent attribute taking its neutral default."""

    start: Optional[int] = None
    increment: Optional[int] = None
    min: Optional[int] = None
    max: Optional[int] = None
    cache: Optional[int] = None
    cycle: Optional[bool] = None


@dataclass
class ColumnState:
    """ColumnState is what a column looked like before an alter_column changed it."""

    type: Optional[Type] = None
    nullable: Optional[bool] = None
    default: Optional[Default] = None
    no_default: Optional[bool] = None
