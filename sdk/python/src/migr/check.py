"""docs/ir.md §9.1, run again on this side.

The host decodes every operation and runs all of this a second time, so a check here is not what
makes a bad operation safe. It is here for two reasons: the failure names the call that built it
rather than a JSON document, and two SDKs must refuse the same operations before the byte-for-byte
comparison can mean anything. §9.1 is structure only.
"""

from __future__ import annotations

import json
from typing import Any, Callable, Optional, Sequence

from migr.column import ACTIONS, FUNCTIONS, IDENTITIES, STORAGES, Action, Column, Default, Generated
from migr.define import ColumnState, ExtensionDef, IndexDef, IndexKey, SequenceDef, TableDef
from migr.error import OperationError
from migr.operation import TRANSFORMS, Operation


def _quote(value: Any) -> str:
    """_quote renders a value as JSON, matching the TS SDK's JSON.stringify in a message."""
    return json.dumps(value, ensure_ascii=False)


_JS_WHITESPACE = (
    "\t\n\x0b\x0c\r \xa0\u1680"
    "\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a"
    "\u2028\u2029\u202f\u205f\u3000\ufeff"
)
"""_JS_WHITESPACE is every code point JavaScript's String.prototype.trim strips, which str.strip does not match."""


def js_trim(text: str) -> str:
    """js_trim strips the WhiteSpace and LineTerminator set JS trim does, so two SDKs judge blank alike."""
    return text.strip(_JS_WHITESPACE)


def js_blank(text: str) -> bool:
    """js_blank reports whether a string is empty once JS trim has run, which is how TS judges blank."""
    return js_trim(text) == ""


def check(op: Operation) -> None:
    """check reports an operation the engine would refuse, before it is sent."""
    kind = op.op

    if kind == "create_table":
        return _check_create_table(op)
    if kind == "drop_table":
        _require_name("table", op.table)

        return _check_table_def(op.from_)
    if kind == "rename_table":
        return _require_rename("table", op.from_, op.to)
    if kind == "add_column":
        _require_name("table", op.table)

        return _check_column(op.column)
    if kind == "drop_column":
        return _check_drop_column(op.table, op.column, op.from_)
    if kind == "rename_column":
        _require_name("table", op.table)

        return _require_rename("column", op.from_, op.to)
    if kind == "alter_column":
        return _check_alter_column(op)
    if kind == "add_index":
        _require_named(op.table, op.name)

        return _check_index_def(op, "")
    if kind == "add_unique":
        return _require_named_columns(op.table, op.name, op.columns)
    if kind == "drop_index":
        _require_named(op.table, op.name)

        return _check_index_def(op.from_, "from.")
    if kind == "drop_unique":
        _require_named(op.table, op.name)

        return _check_columns_def(op.from_)
    if kind == "add_foreign_key":
        return _check_add_foreign_key(op)
    if kind == "drop_foreign_key":
        _require_named(op.table, op.name)

        return _check_foreign_key_def(op.from_)
    if kind == "add_check":
        _require_named(op.table, op.name)

        return _require_name("expression", op.expression)
    if kind == "drop_check":
        _require_named(op.table, op.name)

        return _check_check_def(op.from_)
    if kind == "add_primary_key":
        _require_name("table", op.table)
        _require_columns("columns", op.columns)

        return _require_distinct_in("columns", op.columns)
    if kind == "drop_primary_key":
        _require_name("table", op.table)

        return _check_columns_def(op.from_)
    if kind == "create_view":
        _require_name("view", op.view)
        _require_name("query", op.query)

        return _check_view_def(op.from_)
    if kind == "drop_view":
        _require_name("view", op.view)

        return _check_view_def(op.from_)
    if kind == "set_comment":
        return _check_set_comment(op)
    if kind == "create_sequence":
        _require_name("sequence", op.sequence)

        return _check_sequence_def(op)
    if kind == "drop_sequence":
        _require_name("sequence", op.sequence)

        return _check_sequence_def(op.from_)
    if kind == "alter_sequence":
        return _check_alter_sequence(op)
    if kind == "create_extension":
        _require_name("extension", op.extension)

        return _check_extension_def(op)
    if kind == "drop_extension":
        _require_name("extension", op.extension)

        return _check_extension_def(op.from_)
    if kind == "raw":
        _require_name("driver", op.driver)

        return _require_name("sql", op.sql)
    if kind == "data_copy":
        return _check_data_copy(op)
    if kind == "data_backfill":
        return _check_data_backfill(op)
    if kind == "data_transform":
        return _check_data_transform(op)

    raise OperationError(f"{_quote(kind)} is not an operation this IR version defines")


def _check_set_comment(op: Operation) -> None:
    """_check_set_comment reports a comment naming no table, or carrying an empty text, new or prior."""
    _require_name("table", op.table)
    _check_comment("comment", op.comment)
    _check_comment("from.comment", op.from_.comment if op.from_ is not None else None)


def _check_alter_sequence(op: Operation) -> None:
    """_check_alter_sequence reports an alter naming no sequence, counting impossibly, or changing nothing."""
    _require_name("sequence", op.sequence)
    _check_sequence_def(op.set)

    if op.from_ is None:
        return

    _check_sequence_def(op.from_)

    if _sequences_equal(op.set, op.from_):
        raise OperationError('"set" counts exactly as "from" does, so there is nothing to alter')


_INT64_LOW = -(2**63)
_INT64_HIGH = 2**63 - 1
"""_INT64_LOW and _INT64_HIGH are the engine's own extremes, which an absent bound counts away from."""


def _check_sequence_def(raw: Optional[SequenceDef]) -> None:
    """_check_sequence_def reports a definition no engine can create: no step, bad cache, or a start out of bounds."""
    if raw is None:
        return

    if raw.increment == 0:
        raise OperationError("increment is 0, which never moves; omit it for 1")

    if raw.cache is not None and raw.cache < 1:
        raise OperationError(
            f"cache is {raw.cache}; it reserves at least 1 value, and omitting it means 1"
        )

    low = _effective_min(raw)
    high = _effective_max(raw)

    if low is not None and high is not None and low >= high:
        raise OperationError(
            f"min {low} is not below max {high} (a bound left out means 1 for min ascending and -1 for max descending)"
        )

    start = _effective_start(raw)

    if low is not None and start < low:
        raise OperationError(f"start {start} is below min {low}")

    if high is not None and start > high:
        raise OperationError(f"start {start} is above max {high}")


def _ascending(def_: SequenceDef) -> bool:
    """_ascending reports whether the sequence counts up, which decides what an absent bound means."""
    return def_.increment is None or def_.increment > 0


def _effective_min(def_: SequenceDef) -> Optional[int]:
    """_effective_min is the lowest value, which the engine's own lowest states as -2^63 or by leaving it out."""
    if _ascending(def_):
        return def_.min if def_.min is not None else 1

    return def_.min if def_.min is not None and def_.min != _INT64_LOW else None


def _effective_max(def_: SequenceDef) -> Optional[int]:
    """_effective_max is the highest value, which the engine's own highest states as 2^63-1 or by leaving it out."""
    if not _ascending(def_):
        return def_.max if def_.max is not None else -1

    return def_.max if def_.max is not None and def_.max != _INT64_HIGH else None


def _effective_start(def_: SequenceDef) -> int:
    """_effective_start is the first value, which the bound it counts away from decides when none is stated."""
    if def_.start is not None:
        return def_.start

    return _effective_min(def_) if _ascending(def_) else _effective_max(def_)


def _sequence_canonical(def_: SequenceDef) -> SequenceDef:
    """_sequence_canonical returns the definition with every attribute that states its own default left absent."""
    canonical = SequenceDef()

    if def_.cycle is True:
        canonical.cycle = True

    increment = def_.increment if def_.increment is not None else 1
    if increment != 1:
        canonical.increment = increment

    if def_.min is not None and (
        (_ascending(def_) and def_.min != 1) or (not _ascending(def_) and def_.min != _INT64_LOW)
    ):
        canonical.min = def_.min

    if def_.max is not None and (
        (_ascending(def_) and def_.max != _INT64_HIGH) or (not _ascending(def_) and def_.max != -1)
    ):
        canonical.max = def_.max

    if def_.start is not None and def_.start != _effective_start(canonical):
        canonical.start = def_.start

    cache = def_.cache if def_.cache is not None else 1
    if cache != 1:
        canonical.cache = cache

    return canonical


def _sequences_equal(a: SequenceDef, b: SequenceDef) -> bool:
    """_sequences_equal reports whether two definitions count the same way, whichever defaults each spelled out."""
    left = _sequence_canonical(a)
    right = _sequence_canonical(b)

    return (
        (left.cycle or False) == (right.cycle or False)
        and left.start == right.start
        and left.increment == right.increment
        and left.min == right.min
        and left.max == right.max
        and left.cache == right.cache
    )


def _check_extension_def(def_: Optional[ExtensionDef]) -> None:
    """_check_extension_def reports a stated version no server could name, which an empty or padded one is."""
    if def_ is None or def_.version is None:
        return

    if js_blank(def_.version) or js_trim(def_.version) != def_.version:
        raise OperationError(
            f"version {_quote(def_.version)} is empty or padded; omit it for the server's default"
        )


def _check_comment(field: str, comment: Optional[str]) -> None:
    """_check_comment refuses an empty comment, wherever one is carried, since no engine stores one."""
    if comment == "":
        raise OperationError(f'"{field}" is empty; omit it to remove the comment')


def _check_data_copy(op: Operation) -> None:
    """_check_data_copy reports a copy naming no table, copying a table into itself, or writing a column twice."""
    _require_name("from", op.from_)
    _require_name("to", op.to)

    if op.from_ == op.to:
        raise OperationError(
            f"from and to both name {_quote(op.from_)}, and a table copied into itself "
            "duplicates every row"
        )

    if len(op.columns) == 0:
        raise OperationError("columns must list at least one column to copy")

    written: set[str] = set()

    for at, pair in enumerate(op.columns):
        if js_blank(pair.from_) or js_blank(pair.to):
            raise OperationError(
                f"columns[{at}] must name both the column it reads and the one it writes"
            )

        if pair.to in written:
            raise OperationError(
                f"columns[{at}] writes {_quote(pair.to)}, which an earlier pair already writes"
            )

        written.add(pair.to)


def _check_data_backfill(op: Operation) -> None:
    """_check_data_backfill reports a backfill naming no column, no type, or no value."""
    _check_target(op.table, op.column, op.type)

    if op.value is None:
        raise OperationError("value is required: a backfill writes a literal or a neutral function")

    _within("value", lambda: _check_default(op.value))


def _check_data_transform(op: Operation) -> None:
    """_check_data_transform reports a transform naming no columns, an unknown function, or a copy into itself."""
    _check_target(op.table, op.column, op.type)
    _require_name("from", op.from_)

    if op.function not in TRANSFORMS:
        raise OperationError(
            f"unknown function {_quote(op.function)} (expected one of: {', '.join(TRANSFORMS)})"
        )

    if op.function == "copy" and op.from_ == op.column:
        raise OperationError(f"copies {_quote(op.column)} into itself, which changes nothing")


def _check_target(table: str, column: str, type_: Optional[str]) -> None:
    """_check_target reports a write naming no table, no column, or no type for that column."""
    _require_name("table", table)
    _require_name("column", column)

    if type_ is None or js_blank(type_):
        raise OperationError(
            f"type is required: it is the type {_quote(column)} holds, which every driver "
            "renders the value in"
        )


def check_all(ops: Sequence[Operation]) -> None:
    """check_all reports the first operation of an emit the engine would refuse, naming which."""
    for at, op in enumerate(ops):
        try:
            check(op)
        except Exception as thrown:
            raise OperationError(
                f"invalid operation {at + 1} ({op.op}): {_message_of(thrown)}",
                f"{at + 1} ({op.op})",
            )


def _message_of(thrown: Any) -> str:
    """_message_of renders what a check raised, since anything can be raised."""
    return str(thrown)


def _check_create_table(op: Operation) -> None:
    """_check_create_table reports a table created with no name, no columns, or a key naming something else."""
    _require_name("table", op.table)

    if len(op.columns) == 0:
        raise OperationError("columns must list at least one column")

    declared: set[str] = set()

    for at, column in enumerate(op.columns):
        _within(f"columns[{at}]", lambda column=column: _check_column(column))

        if column.name in declared:
            raise OperationError(f"column {_quote(column.name)} is declared more than once")

        declared.add(column.name)

    _check_comment("comment", op.comment)
    _check_key_columns("primary_key", op.primary_key, declared)


def _check_drop_column(table: str, column: str, from_: Optional[Column]) -> None:
    """_check_drop_column reports a drop naming no column, or recording one that is not the column dropped."""
    _require_name("table", table)
    _require_name("column", column)

    if from_ is None:
        return

    _within("from", lambda: _check_column(from_))

    if from_.name != column:
        raise OperationError(
            f"from.name {_quote(from_.name)} does not name the column being dropped "
            f"({_quote(column)})"
        )


def _check_alter_column(op: Operation) -> None:
    """_check_alter_column reports an alteration that is unusable, contradictory, or asks for nothing."""
    _require_name("table", op.table)
    _require_name("column", op.column)

    if op.type is not None:
        _require_name("type", op.type)

    if op.default is not None and op.drop_default is True:
        raise OperationError("default and drop_default cannot both be set")

    _check_default(op.default)
    _within("from", lambda: _check_column_state(op.from_))

    if (
        op.type is None
        and op.nullable is None
        and op.default is None
        and op.drop_default is not True
    ):
        raise OperationError(
            "requests no change: set at least one of type, nullable, default, drop_default"
        )


def _check_add_foreign_key(op: Operation) -> None:
    """_check_add_foreign_key reports a key whose two sides are unnamed, unequal, or badly qualified."""
    _require_named_columns(op.table, op.name, op.columns)
    _require_name("references_table", op.references_table)
    _require_columns("references_columns", op.references_columns)
    _require_paired(op.columns, op.references_columns, "columns", "references_columns")
    _check_action("on_delete", op.on_delete)
    _check_action("on_update", op.on_update)


def _check_column(column: Column) -> None:
    """_check_column reports a column that names itself with no name, or carries no usable type."""
    _require_name("column name", column.name)
    _within(f"column {_quote(column.name)}", lambda: _check_column_body(column))


def _check_column_body(column: Column) -> None:
    """_check_column_body runs the checks whose failures name the column they are about."""
    _require_name("type", column.type)
    _check_default(column.default)
    _check_comment("comment", column.comment)
    _check_generated(column.generated)

    if column.generated is not None and column.default is not None:
        raise OperationError("a generated column computes its value, so it takes no default")

    _check_identity(column)


def _check_identity(column: Column) -> None:
    """_check_identity reports an identity that is unknown, or that numbers a column no engine numbers."""
    if column.identity is None:
        return

    if column.identity not in IDENTITIES:
        raise OperationError(
            f'identity {_quote(column.identity)} is neither "by_default" nor "always"'
        )

    if column.type not in ("int16", "int32", "int64"):
        raise OperationError(
            f"identity numbers an int16, int32 or int64 column, and this one is {column.type}"
        )

    if column.nullable is True:
        raise OperationError("an identity column always holds a value, so it cannot be nullable")

    if column.default is not None:
        raise OperationError(
            "an identity column takes its value from its counter, so it takes no default"
        )

    if column.generated is not None:
        raise OperationError("a column is either generated or an identity, not both")


def _check_generated(generated: Optional[Generated]) -> None:
    """_check_generated reports a generated column naming no expression, or an unknown storage."""
    if generated is None:
        return

    if js_blank(generated.expression):
        raise OperationError("generated.expression is required")

    if generated.storage not in STORAGES:
        raise OperationError(
            f'generated.storage {_quote(generated.storage)} is neither "stored" nor "virtual"'
        )


def _check_default(value: Optional[Default]) -> None:
    """_check_default reports a default that names no value, or names two."""
    if value is None:
        return

    if value.literal is None and value.function is None:
        raise OperationError("default must set either literal or function")

    if value.literal is not None and value.function is not None:
        raise OperationError("default must set literal or function, not both")

    if value.literal is not None and not isinstance(value.literal, str):
        raise OperationError(
            f"default literal is carried as a string (docs/ir.md §3.5), not {type(value.literal).__name__}"
        )

    if value.function is not None and value.function not in FUNCTIONS:
        raise OperationError(
            f"unknown default function {_quote(value.function)} "
            f"(expected one of: {', '.join(FUNCTIONS)})"
        )


def _check_table_def(from_: Optional[TableDef]) -> None:
    """_check_table_def reports a recorded definition that could not rebuild a table."""
    if from_ is None:
        return

    if len(from_.columns) == 0:
        raise OperationError("from.columns must list at least one column")

    _check_comment("from.comment", from_.comment)

    declared: set[str] = set()

    for at, column in enumerate(from_.columns):
        _within(f"from.columns[{at}]", lambda column=column: _check_column(column))
        declared.add(column.name)

    _check_key_columns("from.primary_key", from_.primary_key, declared)


def _check_index_def(def_: Optional[IndexDef], field: str) -> None:
    """_check_index_def reports an index that names its key two ways, or badly, or carries a lone unique."""
    if def_ is None:
        return

    columns, keys, where, unique = def_.columns, def_.keys, def_.where, def_.unique

    has_columns = (len(columns) if columns else 0) > 0
    has_keys = (len(keys) if keys else 0) > 0

    if has_columns and has_keys:
        raise OperationError(
            f"an index names its key in {field}columns or in {field}keys, not both"
        )

    if has_keys:
        _check_index_keys(keys or [], field)
    else:
        _require_columns(f"{field}columns", columns or [])
        _require_distinct_in(f"{field}columns", columns or [])

    if where is not None and js_blank(where):
        raise OperationError(f"{field}where is blank; omit it to cover every row")

    if unique is True and not has_keys and where is None:
        raise OperationError(
            "a unique index over plain columns covering every row is add_unique; unique belongs on an "
            "index only alongside keys or where"
        )


def _check_index_keys(keys: Sequence[IndexKey], field: str) -> None:
    """_check_index_keys reports a key part that is not exactly one thing, and a key with no expression."""
    expressions = 0

    for at, part in enumerate(keys):
        if (part.column or "") != "" and (part.expression or "") != "":
            raise OperationError(
                f"{field}keys[{at}] must name a column or an expression, exactly one"
            )

        column = not js_blank(part.column or "")
        expression = not js_blank(part.expression or "")
        if column == expression:
            raise OperationError(
                f"{field}keys[{at}] must name a column or an expression, exactly one"
            )

        if expression:
            expressions += 1

    if expressions == 0:
        raise OperationError(
            f"{field}keys covers only columns, which is what {field}columns says; {field}keys is for "
            "a key with an expression in it"
        )


def _check_columns_def(from_: Any) -> None:
    """_check_columns_def reports a recorded column list that is absent, unnamed, or repeated."""
    if from_ is None:
        return

    _require_columns("from.columns", from_.columns)
    _require_distinct_in("from.columns", from_.columns)


def _check_foreign_key_def(from_: Any) -> None:
    """_check_foreign_key_def reports whether both sides of the recorded key are named and equally wide."""
    if from_ is None:
        return

    _require_columns("from.columns", from_.columns)
    _require_name("from.references_table", from_.references_table)
    _require_columns("from.references_columns", from_.references_columns)
    _require_paired(
        from_.columns, from_.references_columns, "from.columns", "from.references_columns"
    )
    _check_action("from.on_delete", from_.on_delete)
    _check_action("from.on_update", from_.on_update)


def _check_check_def(from_: Any) -> None:
    """_check_check_def reports a recorded expression that is absent."""
    if from_ is not None:
        _require_name("from.expression", from_.expression)


def _check_view_def(from_: Any) -> None:
    """_check_view_def reports a recorded query that is absent."""
    if from_ is not None:
        _require_name("from.query", from_.query)


def _check_column_state(from_: Optional[ColumnState]) -> None:
    """_check_column_state reports a recorded prior state that could not be restored."""
    if from_ is None:
        return

    if from_.type is not None:
        _require_name("type", from_.type)

    if from_.default is not None and from_.no_default is True:
        raise OperationError("from.default and from.no_default cannot both be set")

    _check_default(from_.default)


def _check_key_columns(field: str, key: Optional[Sequence[str]], declared: set[str]) -> None:
    """_check_key_columns reports whether every key column was declared by the table it keys."""
    if key is None:
        return

    if isinstance(key, str):
        raise OperationError(f"{field} must be a list of columns, not a single string")

    for at, name in enumerate(key):
        if name not in declared:
            raise OperationError(f"{field}[{at}]: {_quote(name)} is not a column of this table")


def _check_action(field: str, action: Optional[Action]) -> None:
    """_check_action reports a referential action that is not one of the accepted set."""
    if action is not None and action not in ACTIONS:
        raise OperationError(
            f"unknown {field} action {_quote(action)} (expected one of: {', '.join(ACTIONS)})"
        )


def _require_name(field: str, value: Optional[str]) -> None:
    """_require_name reports whether a required identifier member is present."""
    if value is None or js_blank(value):
        raise OperationError(f"{field} is required")


def _require_columns(field: str, columns: Sequence[str]) -> None:
    """_require_columns reports whether a required column list is present and fully named."""
    if isinstance(columns, str):
        raise OperationError(f"{field} must be a list of columns, not a single string")

    if len(columns) == 0:
        raise OperationError(f"{field} must list at least one column")

    for at, column in enumerate(columns):
        if js_blank(column):
            raise OperationError(f"{field}[{at}] is empty")


def _require_distinct_in(field: str, columns: Sequence[str]) -> None:
    """_require_distinct_in reports whether a named column list mentions any column twice."""
    seen: set[str] = set()

    for column in columns:
        if column in seen:
            raise OperationError(f"{field} lists {_quote(column)} more than once")

        seen.add(column)


def _require_paired(
    columns: Sequence[str], references: Sequence[str], field: str, other: str
) -> None:
    """_require_paired reports two lists that pair by position and are not the same width."""
    if len(columns) != len(references):
        raise OperationError(
            f"{field} has {len(columns)} entries but {other} has {len(references)}"
        )


def _require_rename(subject: str, from_: str, to: str) -> None:
    """_require_rename reports whether a rename names two distinct, non-empty identifiers."""
    _require_name("from", from_)
    _require_name("to", to)

    if from_ == to:
        raise OperationError(f"{subject} rename has the same from and to ({_quote(from_)})")


def _require_named(table: str, name: str) -> None:
    """_require_named reports whether a table and an object name are both present."""
    _require_name("table", table)
    _require_name("name", name)


def _require_named_columns(table: str, name: str, columns: Sequence[str]) -> None:
    """_require_named_columns reports whether a named object over columns is fully specified."""
    _require_named(table, name)
    _require_columns("columns", columns)
    _require_distinct_in("columns", columns)


def _within(field: str, checking: Callable[[], None]) -> None:
    """_within runs a check and prefixes what it reports with the member it was about."""
    try:
        checking()
    except Exception as thrown:
        raise OperationError(f"{field}: {_message_of(thrown)}")
