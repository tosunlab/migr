"""The twenty-three operations, and the shape table that decides their bytes.

docs/ir.md §3.2 fixes member order and §3.6 omits an unset optional rather than writing null, and
§4.2 makes both a compatibility surface: the emitted bytes are hashed, so reordering a member
invalidates every applied migration. Nothing here trusts how a value was written: the encoder
rebuilds every object from the shape below, which is what Go gets from struct field order and its
json tags.

`op` is a ClassVar here where §3.1 says it is not a member of the document; the encoder writes it
first and strips it before decoding, so the tag and the operation's identity cannot disagree.
"""

from __future__ import annotations

import json
import keyword
import math
import re
from dataclasses import dataclass
from typing import Any, ClassVar, List, Optional, Union

from migr.column import Action, Column, Default, Generated
from migr.define import (
    CheckDef,
    ColumnState,
    ColumnsDef,
    CommentDef,
    ExtensionDef,
    ForeignKeyDef,
    IndexDef,
    IndexKey,
    SequenceDef,
    TableDef,
    ViewDef,
)
from migr.error import OperationError
from migr.kind import Kind, is_kind
from migr.type import Type


@dataclass(frozen=True)
class CreateTable:
    """CreateTable creates a table with its columns and, optionally, its primary key."""

    op: ClassVar[str] = "create_table"
    table: str
    columns: List[Column]
    primary_key: Optional[List[str]] = None
    comment: Optional[str] = None


@dataclass(frozen=True)
class DropTable:
    """DropTable removes a table and everything in it."""

    op: ClassVar[str] = "drop_table"
    table: str
    from_: Optional[TableDef] = None


@dataclass(frozen=True)
class RenameTable:
    """RenameTable renames a table, preserving its contents."""

    op: ClassVar[str] = "rename_table"
    from_: str
    to: str


@dataclass(frozen=True)
class AddColumn:
    """AddColumn adds one column to an existing table."""

    op: ClassVar[str] = "add_column"
    table: str
    column: Column


@dataclass(frozen=True)
class DropColumn:
    """DropColumn removes a column and the data it holds."""

    op: ClassVar[str] = "drop_column"
    table: str
    column: str
    from_: Optional[Column] = None


@dataclass(frozen=True)
class RenameColumn:
    """RenameColumn renames a column, preserving its data."""

    op: ClassVar[str] = "rename_column"
    table: str
    from_: str
    to: str


@dataclass(frozen=True)
class AlterColumn:
    """AlterColumn changes a column's type, nullability, or default; at least one is required."""

    op: ClassVar[str] = "alter_column"
    table: str
    column: str
    type: Optional[Type] = None
    nullable: Optional[bool] = None
    default: Optional[Default] = None
    drop_default: Optional[bool] = None
    from_: Optional[ColumnState] = None


@dataclass(frozen=True)
class AddIndex:
    """AddIndex creates an index over the given columns, or over a key with an expression."""

    op: ClassVar[str] = "add_index"
    table: str
    name: str
    columns: Optional[List[str]] = None
    keys: Optional[List[IndexKey]] = None
    where: Optional[str] = None
    unique: Optional[bool] = None


@dataclass(frozen=True)
class DropIndex:
    """DropIndex removes an index. The table's rows are untouched."""

    op: ClassVar[str] = "drop_index"
    table: str
    name: str
    from_: Optional[IndexDef] = None


@dataclass(frozen=True)
class AddForeignKey:
    """AddForeignKey references another table's columns."""

    op: ClassVar[str] = "add_foreign_key"
    table: str
    name: str
    columns: List[str]
    references_table: str
    references_columns: List[str]
    on_delete: Optional[Action] = None
    on_update: Optional[Action] = None


@dataclass(frozen=True)
class DropForeignKey:
    """DropForeignKey removes a foreign key."""

    op: ClassVar[str] = "drop_foreign_key"
    table: str
    name: str
    from_: Optional[ForeignKeyDef] = None


@dataclass(frozen=True)
class AddUnique:
    """AddUnique adds a unique constraint over the given columns."""

    op: ClassVar[str] = "add_unique"
    table: str
    name: str
    columns: List[str]


@dataclass(frozen=True)
class DropUnique:
    """DropUnique removes a unique constraint."""

    op: ClassVar[str] = "drop_unique"
    table: str
    name: str
    from_: Optional[ColumnsDef] = None


@dataclass(frozen=True)
class AddCheck:
    """AddCheck adds a check constraint whose expression is engine SQL and does not port."""

    op: ClassVar[str] = "add_check"
    table: str
    name: str
    expression: str


@dataclass(frozen=True)
class DropCheck:
    """DropCheck removes a check constraint."""

    op: ClassVar[str] = "drop_check"
    table: str
    name: str
    from_: Optional[CheckDef] = None


@dataclass(frozen=True)
class AddPrimaryKey:
    """AddPrimaryKey keys a table that already exists; a new table states its key inline."""

    op: ClassVar[str] = "add_primary_key"
    table: str
    columns: List[str]
    name: Optional[str] = None


@dataclass(frozen=True)
class DropPrimaryKey:
    """DropPrimaryKey removes a table's primary key. The name is optional: MySQL has none."""

    op: ClassVar[str] = "drop_primary_key"
    table: str
    name: Optional[str] = None
    from_: Optional[ColumnsDef] = None


@dataclass(frozen=True)
class CreateView:
    """CreateView creates or replaces a view whose query is engine SQL and does not port."""

    op: ClassVar[str] = "create_view"
    view: str
    query: str
    or_replace: Optional[bool] = None
    from_: Optional[ViewDef] = None


@dataclass(frozen=True)
class DropView:
    """DropView removes a view."""

    op: ClassVar[str] = "drop_view"
    view: str
    from_: Optional[ViewDef] = None


@dataclass(frozen=True)
class SetComment:
    """SetComment sets, replaces or removes the comment on a table, or on one of its columns."""

    op: ClassVar[str] = "set_comment"
    table: str
    column: Optional[str] = None
    comment: Optional[str] = None
    from_: Optional[CommentDef] = None


@dataclass(frozen=True)
class CreateSequence:
    """CreateSequence creates a stand-alone sequence, an attribute left out taking its neutral default."""

    op: ClassVar[str] = "create_sequence"
    sequence: str
    start: Optional[int] = None
    increment: Optional[int] = None
    min: Optional[int] = None
    max: Optional[int] = None
    cache: Optional[int] = None
    cycle: Optional[bool] = None


@dataclass(frozen=True)
class DropSequence:
    """DropSequence removes a stand-alone sequence, and with it the value it had reached."""

    op: ClassVar[str] = "drop_sequence"
    sequence: str
    from_: Optional[SequenceDef] = None


@dataclass(frozen=True)
class AlterSequence:
    """AlterSequence restates how a sequence counts, leaving the value it has reached where it is."""

    op: ClassVar[str] = "alter_sequence"
    sequence: str
    set: SequenceDef
    from_: Optional[SequenceDef] = None


@dataclass(frozen=True)
class CreateExtension:
    """CreateExtension installs an extension, at the server's default version unless one is stated."""

    op: ClassVar[str] = "create_extension"
    extension: str
    version: Optional[str] = None


@dataclass(frozen=True)
class DropExtension:
    """DropExtension removes an extension, and with it everything it installed."""

    op: ClassVar[str] = "drop_extension"
    extension: str
    from_: Optional[ExtensionDef] = None


@dataclass(frozen=True)
class Raw:
    """Raw is the driver-scoped escape hatch: SQL run verbatim against the engine it names."""

    op: ClassVar[str] = "raw"
    driver: str
    sql: str
    no_transaction: Optional[bool] = None


Transform = str
"""Transform names what data_transform applies to its source, the text functions over its text."""

TRANSFORMS: tuple[str, ...] = ("copy", "lower", "upper", "trim")
"""TRANSFORMS lists every transform function, in the order docs/ir.md states them."""


@dataclass
class CopyColumn:
    """CopyColumn is one column data_copy reads from its source table and the column it writes into."""

    from_: str
    to: str


@dataclass(frozen=True)
class DataCopy:
    """DataCopy inserts every row of one table into another, column by named column."""

    op: ClassVar[str] = "data_copy"
    from_: str
    to: str
    columns: List[CopyColumn]


@dataclass(frozen=True)
class DataBackfill:
    """DataBackfill fills the NULLs of one column with a literal or a neutral function, nothing else."""

    op: ClassVar[str] = "data_backfill"
    table: str
    column: str
    type: Type
    value: Default


@dataclass(frozen=True)
class DataTransform:
    """DataTransform rewrites one column of every row from another column, through a neutral function."""

    op: ClassVar[str] = "data_transform"
    table: str
    column: str
    type: Type
    from_: str
    function: Transform


Operation = Union[
    CreateTable,
    DropTable,
    RenameTable,
    AddColumn,
    DropColumn,
    RenameColumn,
    AlterColumn,
    AddIndex,
    DropIndex,
    AddForeignKey,
    DropForeignKey,
    AddUnique,
    DropUnique,
    AddCheck,
    DropCheck,
    AddPrimaryKey,
    DropPrimaryKey,
    CreateView,
    DropView,
    SetComment,
    CreateSequence,
    DropSequence,
    AlterSequence,
    CreateExtension,
    DropExtension,
    Raw,
    DataCopy,
    DataBackfill,
    DataTransform,
]
"""Operation is one schema change a migration emits, which the engine compiles for its driver."""


_UNSET = object()
"""_UNSET marks a member that carries no when_absent, which is not the same as when_absent being None."""


@dataclass(frozen=True)
class Member:
    """Member is one member of an emitted object, and the shape of its value when it has one."""

    name: str
    required: bool = False
    of: Optional["Struct"] = None
    list: bool = False
    when_absent: Any = _UNSET
    omit_empty: bool = False
    int64: bool = False

    @property
    def attr(self) -> str:
        """attr is the Python field the member reads, a keyword member taking a trailing underscore."""
        return self.name + "_" if keyword.iskeyword(self.name) else self.name


@dataclass(frozen=True)
class Struct:
    """Struct is one object's members and the class that holds them, so decode can rebuild it."""

    members: tuple[Member, ...]
    cls: type


Shape = tuple[Member, ...]
"""Shape is one object's members, in the order docs/ir.md lists them."""


def req(
    name: str,
    of: Optional[Struct] = None,
    *,
    list: bool = False,
    when_absent: Any = _UNSET,
    omit_empty: bool = False,
    int64: bool = False,
) -> Member:
    """req declares a member the document says is always present."""
    return Member(name, True, of, list, when_absent, omit_empty, int64)


def opt(
    name: str,
    of: Optional[Struct] = None,
    *,
    list: bool = False,
    when_absent: Any = _UNSET,
    omit_empty: bool = False,
    int64: bool = False,
) -> Member:
    """opt declares a member that is omitted when unset and never emitted as null."""
    return Member(name, False, of, list, when_absent, omit_empty, int64)


_DEFAULT: Shape = (opt("literal"), opt("function"))
"""_DEFAULT is the shape of docs/ir.md §6.2, of which exactly one member is present."""
_DEFAULT_S = Struct(_DEFAULT, Default)

_GENERATED: Shape = (req("expression"), req("storage"))
"""_GENERATED is the shape of a generated column's value: its expression and its storage."""
_GENERATED_S = Struct(_GENERATED, Generated)

_COLUMN: Shape = (
    req("name"),
    req("type"),
    req("nullable", when_absent=False),
    opt("default", _DEFAULT_S),
    opt("comment"),
    opt("generated", _GENERATED_S),
    opt("identity"),
)
"""_COLUMN is the shape of docs/ir.md §6.1, whose nullable is emitted even when false."""
_COLUMN_S = Struct(_COLUMN, Column)

_TABLE_DEF: Shape = (
    req("columns", _COLUMN_S, list=True),
    opt("primary_key", omit_empty=True),
    opt("comment"),
)
"""_TABLE_DEF is what a dropped table held, enough to recreate it."""
_TABLE_DEF_S = Struct(_TABLE_DEF, TableDef)

_COLUMNS_DEF: Shape = (req("columns"),)
"""_COLUMNS_DEF is the bare column list a unique constraint or primary key is."""
_COLUMNS_DEF_S = Struct(_COLUMNS_DEF, ColumnsDef)

_INDEX_KEY: Shape = (opt("column", omit_empty=True), opt("expression", omit_empty=True))
"""_INDEX_KEY is one part of an index key, exactly one of a column or an expression."""
_INDEX_KEY_S = Struct(_INDEX_KEY, IndexKey)

_INDEX_DEF: Shape = (
    opt("columns", omit_empty=True),
    opt("keys", _INDEX_KEY_S, list=True),
    opt("where", omit_empty=True),
    opt("unique", omit_empty=True),
)
"""_INDEX_DEF is everything an index is besides its name, which a drop records."""
_INDEX_DEF_S = Struct(_INDEX_DEF, IndexDef)

_FOREIGN_KEY_DEF: Shape = (
    req("columns"),
    req("references_table"),
    req("references_columns"),
    opt("on_delete", omit_empty=True),
    opt("on_update", omit_empty=True),
)
"""_FOREIGN_KEY_DEF is the definition a dropped foreign key had."""
_FOREIGN_KEY_DEF_S = Struct(_FOREIGN_KEY_DEF, ForeignKeyDef)

_CHECK_DEF: Shape = (req("expression"),)
"""_CHECK_DEF is the expression a dropped check constraint carried."""
_CHECK_DEF_S = Struct(_CHECK_DEF, CheckDef)

_VIEW_DEF: Shape = (req("query"),)
"""_VIEW_DEF is the query a view was defined by."""
_VIEW_DEF_S = Struct(_VIEW_DEF, ViewDef)

_COLUMN_STATE: Shape = (
    opt("type"),
    opt("nullable"),
    opt("default", _DEFAULT_S),
    opt("no_default", omit_empty=True),
)
"""_COLUMN_STATE is what a column looked like before an alter_column changed it."""
_COLUMN_STATE_S = Struct(_COLUMN_STATE, ColumnState)

_COPY_COLUMN: Shape = (req("from"), req("to"))
"""_COPY_COLUMN is one pair data_copy reads and writes."""
_COPY_COLUMN_S = Struct(_COPY_COLUMN, CopyColumn)

_COMMENT_DEF: Shape = (opt("comment"),)
"""_COMMENT_DEF is the comment a set_comment replaced, as {} where there was none."""
_COMMENT_DEF_S = Struct(_COMMENT_DEF, CommentDef)

_EXTENSION_DEF: Shape = (opt("version"),)
"""_EXTENSION_DEF is what an extension is installed at: a version, absent for the server's default."""
_EXTENSION_DEF_S = Struct(_EXTENSION_DEF, ExtensionDef)

_SEQUENCE_DEF: Shape = (
    opt("start", int64=True),
    opt("increment", int64=True),
    opt("min", int64=True),
    opt("max", int64=True),
    opt("cache", int64=True),
    opt("cycle", omit_empty=True),
)
"""_SEQUENCE_DEF is how a sequence counts, each bound an int64 that travels as a decimal string."""
_SEQUENCE_DEF_S = Struct(_SEQUENCE_DEF, SequenceDef)

SHAPES: dict[str, Shape] = {
    "create_table": (
        req("table"),
        req("columns", _COLUMN_S, list=True),
        opt("primary_key", omit_empty=True),
        opt("comment"),
    ),
    "drop_table": (req("table"), opt("from", _TABLE_DEF_S)),
    "rename_table": (req("from"), req("to")),
    "add_column": (req("table"), req("column", _COLUMN_S)),
    "drop_column": (req("table"), req("column"), opt("from", _COLUMN_S)),
    "rename_column": (req("table"), req("from"), req("to")),
    "alter_column": (
        req("table"),
        req("column"),
        opt("type"),
        opt("nullable"),
        opt("default", _DEFAULT_S),
        opt("drop_default", omit_empty=True),
        opt("from", _COLUMN_STATE_S),
    ),
    "add_index": (
        req("table"),
        req("name"),
        opt("columns", omit_empty=True),
        opt("keys", _INDEX_KEY_S, list=True),
        opt("where", omit_empty=True),
        opt("unique", omit_empty=True),
    ),
    "drop_index": (req("table"), req("name"), opt("from", _INDEX_DEF_S)),
    "add_foreign_key": (
        req("table"),
        req("name"),
        req("columns"),
        req("references_table"),
        req("references_columns"),
        opt("on_delete", omit_empty=True),
        opt("on_update", omit_empty=True),
    ),
    "drop_foreign_key": (req("table"), req("name"), opt("from", _FOREIGN_KEY_DEF_S)),
    "add_unique": (req("table"), req("name"), req("columns")),
    "drop_unique": (req("table"), req("name"), opt("from", _COLUMNS_DEF_S)),
    "add_check": (req("table"), req("name"), req("expression")),
    "drop_check": (req("table"), req("name"), opt("from", _CHECK_DEF_S)),
    "add_primary_key": (req("table"), opt("name", omit_empty=True), req("columns")),
    "drop_primary_key": (req("table"), opt("name", omit_empty=True), opt("from", _COLUMNS_DEF_S)),
    "create_view": (
        req("view"),
        req("query"),
        opt("or_replace", omit_empty=True),
        opt("from", _VIEW_DEF_S),
    ),
    "drop_view": (req("view"), opt("from", _VIEW_DEF_S)),
    "set_comment": (
        req("table"),
        opt("column", omit_empty=True),
        opt("comment"),
        opt("from", _COMMENT_DEF_S),
    ),
    "create_sequence": (req("sequence"), *_SEQUENCE_DEF),
    "drop_sequence": (req("sequence"), opt("from", _SEQUENCE_DEF_S)),
    "alter_sequence": (
        req("sequence"),
        req("set", _SEQUENCE_DEF_S),
        opt("from", _SEQUENCE_DEF_S),
    ),
    "create_extension": (req("extension"), opt("version")),
    "drop_extension": (req("extension"), opt("from", _EXTENSION_DEF_S)),
    "raw": (req("driver"), req("sql"), opt("no_transaction", omit_empty=True)),
    "data_copy": (req("from"), req("to"), req("columns", _COPY_COLUMN_S, list=True)),
    "data_backfill": (req("table"), req("column"), req("type"), req("value", _DEFAULT_S)),
    "data_transform": (
        req("table"),
        req("column"),
        req("type"),
        req("from"),
        req("function"),
    ),
}
"""SHAPES holds every operation's members, in the order docs/ir.md §7.3 lists them."""

STRUCTURES: dict[str, Shape] = {"COLUMN": _COLUMN, "DEFAULT": _DEFAULT}
"""STRUCTURES holds the shared structures docs/ir.md §6 defines, for a test that reads them back."""

OP_CLASSES: dict[str, type] = {
    "create_table": CreateTable,
    "drop_table": DropTable,
    "rename_table": RenameTable,
    "add_column": AddColumn,
    "drop_column": DropColumn,
    "rename_column": RenameColumn,
    "alter_column": AlterColumn,
    "add_index": AddIndex,
    "drop_index": DropIndex,
    "add_foreign_key": AddForeignKey,
    "drop_foreign_key": DropForeignKey,
    "add_unique": AddUnique,
    "drop_unique": DropUnique,
    "add_check": AddCheck,
    "drop_check": DropCheck,
    "add_primary_key": AddPrimaryKey,
    "drop_primary_key": DropPrimaryKey,
    "create_view": CreateView,
    "drop_view": DropView,
    "set_comment": SetComment,
    "create_sequence": CreateSequence,
    "drop_sequence": DropSequence,
    "alter_sequence": AlterSequence,
    "create_extension": CreateExtension,
    "drop_extension": DropExtension,
    "raw": Raw,
    "data_copy": DataCopy,
    "data_backfill": DataBackfill,
    "data_transform": DataTransform,
}
"""OP_CLASSES maps each kind to the dataclass decode rebuilds for it."""


def _sanitized(value: Any) -> Any:
    """_sanitized replaces NaN and the infinities with None, which JSON.stringify renders as null."""
    if isinstance(value, bool) or isinstance(value, int):
        return value

    if isinstance(value, float):
        return None if math.isnan(value) or math.isinf(value) else value

    if isinstance(value, dict):
        return {key: _sanitized(member) for key, member in value.items()}

    if isinstance(value, (list, tuple)):
        return [_sanitized(member) for member in value]

    return value


def _has_surrogate(text: str) -> bool:
    """_has_surrogate reports whether a rendered document still holds a lone surrogate code point."""
    return any(0xD800 <= ord(character) <= 0xDFFF for character in text)


def _escape_surrogates(text: str) -> str:
    """_escape_surrogates writes each lone surrogate as \\uXXXX, which JSON.stringify emits and UTF-8 cannot."""
    return "".join(
        f"\\u{ord(character):04x}" if 0xD800 <= ord(character) <= 0xDFFF else character
        for character in text
    )


def stringify(value: Any) -> str:
    """stringify renders a value exactly as JavaScript's JSON.stringify does for the values this SDK emits."""
    text = json.dumps(_sanitized(value), ensure_ascii=False, separators=(",", ":"))

    return _escape_surrogates(text) if _has_surrogate(text) else text


def _quote(value: Any) -> str:
    """_quote renders a value inside a message as JSON, matching the TS SDK's JSON.stringify."""
    return json.dumps(value, ensure_ascii=False)


def document_of(op: Operation) -> dict:
    """document_of renders one operation as the members the document defines, in its order."""
    built: dict = {"op": op.op}
    built.update(_ordered(op, SHAPES[op.op]))

    return built


def encode(op: Operation) -> str:
    """encode renders one operation as the exact bytes the engine hashes."""
    return stringify(document_of(op))


def carries_comment(op: Operation) -> bool:
    """carries_comment reports whether an operation other than set_comment carries a comment (irVersion 4)."""
    if op.op == "create_table":
        return op.comment is not None or any(c.comment is not None for c in op.columns)

    if op.op == "add_column":
        return op.column.comment is not None

    if op.op == "drop_table":
        return op.from_ is not None and (
            op.from_.comment is not None or any(c.comment is not None for c in op.from_.columns)
        )

    if op.op == "drop_column":
        return op.from_ is not None and op.from_.comment is not None

    return False


def carries_generated(op: Operation) -> bool:
    """carries_generated reports whether an operation carries a generated column (irVersion 4)."""
    if op.op == "create_table":
        return any(column.generated is not None for column in op.columns)

    if op.op == "add_column":
        return op.column.generated is not None

    if op.op == "drop_table":
        return op.from_ is not None and any(
            column.generated is not None for column in op.from_.columns
        )

    if op.op == "drop_column":
        return op.from_ is not None and op.from_.generated is not None

    return False


def carries_identity(op: Operation) -> bool:
    """carries_identity reports whether an operation carries an identity column (irVersion 4)."""
    if op.op == "create_table":
        return any(column.identity is not None for column in op.columns)

    if op.op == "add_column":
        return op.column.identity is not None

    if op.op == "drop_table":
        return op.from_ is not None and any(
            column.identity is not None for column in op.from_.columns
        )

    if op.op == "drop_column":
        return op.from_ is not None and op.from_.identity is not None

    return False


def extended_index(op: Operation) -> bool:
    """extended_index reports an add_index, or a drop_index's record, using what irVersion 4 added."""
    if op.op == "add_index":
        return (len(op.keys) if op.keys else 0) > 0 or op.where is not None or op.unique is True

    if op.op == "drop_index" and op.from_ is not None:
        d = op.from_

        return (len(d.keys) if d.keys else 0) > 0 or d.where is not None or d.unique is True

    return False


def _ordered(value: Any, shape: Shape) -> dict:
    """_ordered rebuilds one object in the order the document lists its members."""
    built: dict = {}

    for member in shape:
        held = getattr(value, member.attr, None)

        if held is None and member.when_absent is not _UNSET:
            held = member.when_absent

        if not _omitted(held, member):
            built[member.name] = _converted(held, member)

    return built


def _omitted(held: Any, member: Member) -> bool:
    """_omitted reports whether a member is left out, which §3.6 says of every unset optional."""
    if held is None:
        return True

    if not member.omit_empty:
        return False

    return held == "" or held is False or (isinstance(held, (list, tuple)) and len(held) == 0)


_INT64_MIN = -(2**63)
_INT64_MAX = 2**63 - 1
"""_INT64_MIN and _INT64_MAX bound the int64 a sequence attribute travels as (docs/ir.md §3.5)."""

_CANONICAL = re.compile(r"^(0|-?[1-9][0-9]*)$")
"""_CANONICAL is the one spelling an int64 attribute has on the wire: no +, no leading zero, no -0."""


def _int64_string(held: Any) -> str:
    """_int64_string renders an int64 attribute as the canonical decimal string the wire carries."""
    if not isinstance(held, int) or isinstance(held, bool):
        raise OperationError(f"{_quote(held)} is not an integer a sequence can count by")

    if held < _INT64_MIN or held > _INT64_MAX:
        raise OperationError(f"{held} does not fit in a 64-bit integer")

    return str(held)


def _int64_value(held: Any, path: str) -> int:
    """_int64_value reads a canonical decimal string back into the int a sequence attribute is."""
    if not isinstance(held, str) or _CANONICAL.fullmatch(held) is None:
        raise OperationError(f"{path} is not a canonical decimal integer: {_quote(held)}")

    value = int(held)

    if value < _INT64_MIN or value > _INT64_MAX:
        raise OperationError(f"{path} does not fit in a 64-bit integer")

    return value


def _converted(held: Any, member: Member) -> Any:
    """_converted renders one member's value, recursing into the shape it declares."""
    if member.int64:
        return _int64_string(held)

    if member.of is None:
        return held

    if member.list:
        return [_ordered(each, member.of.members) for each in held]

    return _ordered(held, member.of.members)


def decode(document: Any) -> Operation:
    """decode reads one IR document as the operation this copy declares for it."""
    members = _object_of(document, "operation")
    named = members.get("op")

    if not is_kind(named):
        raise OperationError(f"{_quote(named)} is not an operation this IR version defines")

    rest = {name: value for name, value in members.items() if name != "op"}

    return OP_CLASSES[named](**_read(rest, SHAPES[named], named))


def _read(members: dict, shape: Shape, path: str) -> dict:
    """_read builds one object's keyword arguments, refusing a member this copy does not declare."""
    declared = {member.name: member for member in shape}

    for name in members:
        if name not in declared:
            raise OperationError(f"{path} carries {_quote(name)}, which it does not define")

    built: dict = {}

    for member in shape:
        held = members.get(member.name)

        if held is None:
            if member.required and member.when_absent is _UNSET:
                raise OperationError(
                    f"{path} states no {_quote(member.name)}, which this operation requires"
                )

            continue

        built[member.attr] = _restored(held, member, f"{path}.{member.name}")

    return built


def _restored(held: Any, member: Member, path: str) -> Any:
    """_restored reads one member's value, recursing into the shape it declares."""
    if member.int64:
        return _int64_value(held, path)

    if member.of is None:
        return held

    if member.list:
        items = _list_of(held, path)

        return [
            member.of.cls(**_read(_object_of(each, f"{path}[{at}]"), member.of.members, f"{path}[{at}]"))
            for at, each in enumerate(items)
        ]

    return member.of.cls(**_read(_object_of(held, path), member.of.members, path))


def _object_of(value: Any, path: str) -> dict:
    """_object_of refuses a document member that should be an object and is not."""
    if not isinstance(value, dict):
        raise OperationError(f"{path} is not an object")

    return value


def _list_of(value: Any, path: str) -> list:
    """_list_of refuses a document member that should be a list and is not."""
    if not isinstance(value, list):
        raise OperationError(f"{path} is not a list")

    return value
