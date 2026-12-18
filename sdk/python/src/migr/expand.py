"""One column replaced through four migrations of its own: expand, backfill, swap, contract.

The same declaration as the Go SDK's ReplaceColumn, emitting the same bytes. Each phase is a
migration a file exports, and the replacement is restated in every one of those files, so an applied
file cannot change what it emits underneath its checksum. Swap and contract are unsafe while an older
app version is still serving, and each says so with a warning sent in both modes.
"""

from __future__ import annotations

import dataclasses
import json
from typing import Optional

from .column import Column, Default
from .migration import Migration, Phase
from .operation import TRANSFORMS
from .schema import Schema
from .type import Type


class ReplacementError(Exception):
    """ReplacementError reports a column replacement that cannot be carried out as it is declared."""

    def __init__(self, message: str) -> None:
        super().__init__(f"this column replacement cannot be carried out: {message}")


@dataclasses.dataclass(frozen=True)
class _Declared:
    """Everything one replacement states, which every phase reads and none changes."""

    table: str
    column: str
    was_type: Type
    was_null: bool
    was_default: Optional[Default]
    type: Type
    null: bool
    default: Optional[Default]
    fn: str
    renamed: Optional[str]
    via: Optional[str]
    retired: Optional[str]


class Replacement:
    """Replacement is one column replaced through expand, backfill, swap and contract."""

    def __init__(self, declared: _Declared) -> None:
        self._d = declared

    def was_null(self) -> "Replacement":
        """was_null records that the column accepts NULL before expand, which is not assumed."""
        return Replacement(dataclasses.replace(self._d, was_null=True))

    def was_default(self, value: Default) -> "Replacement":
        """was_default records the default the column carries before expand."""
        return Replacement(dataclasses.replace(self._d, was_default=value))

    def with_(self, type: Type) -> "Replacement":
        """with_ names the type the column becomes."""
        return Replacement(dataclasses.replace(self._d, type=type))

    def null(self) -> "Replacement":
        """null lets the replacing column accept NULL, which it does not by default."""
        return Replacement(dataclasses.replace(self._d, null=True))

    def default(self, value: Default) -> "Replacement":
        """default gives the replacing column a default, from the moment expand adds it."""
        return Replacement(dataclasses.replace(self._d, default=value))

    def through(self, fn: str) -> "Replacement":
        """through names what the backfill applies to the old column, which is copy by default."""
        return Replacement(dataclasses.replace(self._d, fn=fn))

    def rename_to(self, name: str) -> "Replacement":
        """rename_to ends the column under a new name, so swap renames nothing and contract drops the old."""
        return Replacement(dataclasses.replace(self._d, renamed=name))

    def via(self, name: str) -> "Replacement":
        """via names the column the new values are built in until swap, <column>_next by default."""
        return Replacement(dataclasses.replace(self._d, via=name))

    def retire(self, name: str) -> "Replacement":
        """retire names the old column between swap and contract, <column>_old by default."""
        return Replacement(dataclasses.replace(self._d, retired=name))

    def validate(self) -> None:
        """validate throws what makes this replacement impossible to carry out, reaching no database."""
        _validate(self._d)

    def expand(self) -> Migration:
        """expand is the migration that adds the replacing column, nullable whatever it ends as."""
        return _expand_phase(self._d)

    def backfill(self) -> Migration:
        """backfill is the migration that fills the replacing column from the old one, in chunks."""
        return _backfill_phase(self._d)

    def swap(self) -> Migration:
        """swap is the unsafe migration after which the replacing column is the one an app uses."""
        return _swap_phase(self._d)

    def contract(self) -> Migration:
        """contract is the unsafe migration that drops the old column."""
        if self._d.fn == "copy":
            return _contract_phase(self._d)
        return _lossy_contract_phase(self._d)


def replace_column(table: str, column: str, was: Type) -> Replacement:
    """replace_column declares a change to one NOT NULL column of the given type, in four phases."""
    return Replacement(
        _Declared(
            table=table,
            column=column,
            was_type=was,
            was_null=False,
            was_default=None,
            type=was,
            null=False,
            default=None,
            fn="copy",
            renamed=None,
            via=None,
            retired=None,
        )
    )


def _next(d: _Declared) -> str:
    """_next is the name the replacing column carries from expand until swap."""
    if d.renamed is not None:
        return d.renamed
    if d.via is not None:
        return d.via
    return f"{d.column}_next"


def _old(d: _Declared) -> str:
    """_old is the name the replaced column carries from swap until contract drops it."""
    if d.renamed is not None:
        return d.column
    if d.retired is not None:
        return d.retired
    return f"{d.column}_old"


def _final(d: _Declared) -> str:
    """_final is the name the replacing column ends under."""
    return d.renamed if d.renamed is not None else d.column


def _staged(d: _Declared) -> Column:
    """_staged is the replacing column as expand adds it: its final type and default, and nullable."""
    return _with_default(Column(name=_next(d), type=d.type, nullable=True), d.default)


def _retired_column(d: _Declared) -> Column:
    """_retired_column is the old column as contract finds it: its own type and default, and nullable."""
    return _with_default(Column(name=_old(d), type=d.was_type, nullable=True), d.was_default)


def _with_default(column: Column, value: Optional[Default]) -> Column:
    """_with_default adds a default to a column where there is one, leaving it absent otherwise."""
    if value is not None:
        column.default = value
    return column


def _validate(d: _Declared) -> None:
    """_validate throws a blank or colliding name, an unknown function, or a replacement of nothing."""
    refusal = _check_names(d) or _check_columns(d)
    if refusal is not None:
        raise ReplacementError(refusal)


def _check_names(d: _Declared) -> Optional[str]:
    """_check_names states a blank name, a name used for two columns, or both kinds of name."""
    if d.table.strip() == "":
        return "table is required"
    if d.column.strip() == "":
        return "column is required"
    if d.renamed is not None and (d.via is not None or d.retired is not None):
        return (
            f"renameTo({json.dumps(d.renamed)}) ends the column under a name of its own, "
            "so via and retire name nothing"
        )
    if d.renamed is None and (_next(d) == d.column or _old(d) == d.column):
        return (
            f"{json.dumps(d.column)} is the column being replaced, and cannot also name the "
            "column it is built in or retired as"
        )
    if d.renamed is not None and d.renamed == d.column:
        return f"renameTo({json.dumps(d.renamed)}) names the column it renames"
    if _next(d) == _old(d):
        return f"{json.dumps(_next(d))} cannot name both the new column and the retired one"
    return None


def _check_columns(d: _Declared) -> Optional[str]:
    """_check_columns states an unknown function, or a replacement that would change nothing."""
    if d.fn not in TRANSFORMS:
        return f"unknown function {json.dumps(d.fn)} (expected one of: {', '.join(TRANSFORMS)})"
    if _unchanged(d):
        return (
            f"{json.dumps(d.column)} keeps its name, its type, its nullability and its values, "
            "so there is nothing to replace -- name a type with with, a function with through, "
            "or a name with renameTo"
        )
    return None


def _unchanged(d: _Declared) -> bool:
    """_unchanged reports a replacement that would rebuild a column into exactly what it was."""
    return (
        d.renamed is None
        and d.fn == "copy"
        and d.type == d.was_type
        and d.null == d.was_null
        and _literal_of(d.default) == _literal_of(d.was_default)
        and _function_of(d.default) == _function_of(d.was_default)
    )


def _literal_of(value: Optional[Default]) -> Optional[str]:
    """_literal_of reads a default's literal, if it has one."""
    return None if value is None else value.literal


def _function_of(value: Optional[Default]) -> Optional[str]:
    """_function_of reads a default's function, if it has one."""
    return None if value is None else value.function


def _quoted(d: _Declared, column: str) -> str:
    """_quoted names a column of the replacement's table as an operator reads it."""
    return f"{json.dumps(d.table)}.{json.dumps(column)}"


def _unsafe(s: Schema, d: _Declared, step_name: str, consequence: str) -> None:
    """_unsafe files the warning an unsafe step carries, in both modes, so a preview shows it too."""
    s.log(
        "warn",
        f"unsafe step: {step_name}: {consequence}",
        {"table": d.table, "column": d.column, "step": step_name},
    )


def _swap_consequence(d: _Declared) -> str:
    """_swap_consequence says what swap changes under an app version that is still serving."""
    if d.renamed is not None:
        return (
            f"{_quoted(d, d.column)} stops being required and {_quoted(d, d.renamed)} becomes the "
            "column an app writes, so every app version still serving must already write it"
        )
    return (
        f"{_quoted(d, d.column)} now names the new column and {_quoted(d, _old(d))} the old one, "
        "so every app version still serving must already read and write the new one"
    )


def _step(d: _Declared, name: str, after: Optional[str] = None) -> Phase:
    """_step declares one phase of a replacement, named by its table and column, waiting on the prior."""
    return Phase(change=f"{d.table}.{d.column}", name=name, after=after)


def _expand_phase(d: _Declared) -> Migration:
    """_expand_phase adds the replacing column, nullable, so no app version writing the table is refused."""

    def up(s: Schema) -> None:
        _validate(d)
        column = _staged(d)
        change = s.table(d.table).add_column(column.name, column.type).null()
        (change if column.default is None else change.default(column.default)).apply()

    def down(s: Schema) -> None:
        _validate(d)
        _unsafe(
            s,
            d,
            "expand down",
            f"drops {_quoted(d, _next(d))}, which an app version that writes both columns still writes",
        )
        s.table(d.table).drop_column(_next(d)).was(_staged(d)).apply()

    return Migration(up=up, down=down, validate=lambda: _validate(d), phase=_step(d, "expand"))


def _backfill_phase(d: _Declared) -> Migration:
    """_backfill_phase fills the replacing column from the old one, and undoes nothing of its own."""

    def up(s: Schema) -> None:
        _validate(d)
        s.table(d.table).transform(_next(d), d.type, d.column, d.fn).apply()

    def down(s: Schema) -> None:
        _validate(d)

    return Migration(
        up=up, down=down, validate=lambda: _validate(d), phase=_step(d, "backfill", "expand")
    )


def _swap_phase(d: _Declared) -> Migration:
    """_swap_phase relaxes the old column, tightens the new one, and in the keep-name form swaps names."""

    def up(s: Schema) -> None:
        _validate(d)
        _unsafe(s, d, "swap", _swap_consequence(d))
        table = s.table(d.table)
        if not d.was_null:
            table.alter_column(d.column).null().was_nullable(False)
        if not d.null:
            table.alter_column(_next(d)).not_null().was_nullable(True)
        if d.renamed is None:
            table.rename_column(d.column, _old(d)).rename_column(_next(d), d.column)
        table.apply()

    def down(s: Schema) -> None:
        _validate(d)
        _unsafe(
            s,
            d,
            "swap down",
            f"{_quoted(d, d.column)} is the column an app reads again, so every app version still "
            "serving must already read it",
        )
        table = s.table(d.table)
        if d.renamed is None:
            table.rename_column(d.column, _next(d)).rename_column(_old(d), d.column)
        if not d.null:
            table.alter_column(_next(d)).null().was_nullable(False)
        if not d.was_null:
            table.alter_column(d.column).not_null().was_nullable(True)
        table.apply()

    return Migration(
        up=up, down=down, validate=lambda: _validate(d), phase=_step(d, "swap", "backfill")
    )


def _contract_up(s: Schema, d: _Declared) -> None:
    """_contract_up drops the old column and the values in it, recording it as swap left it."""
    _validate(d)
    _unsafe(
        s,
        d,
        "contract",
        f"drops {_quoted(d, _old(d))} and the values in it, so no app version still serving may read it",
    )
    s.table(d.table).drop_column(_old(d)).was(_retired_column(d)).apply()


def _contract_phase(d: _Declared) -> Migration:
    """_contract_phase drops the old column, and its down copies the values back from the new one."""

    def down(s: Schema) -> None:
        _validate(d)
        retired = _retired_column(d)
        added = s.table(d.table).add_column(retired.name, retired.type).null()
        source = added if retired.default is None else added.default(retired.default)
        source.transform(retired.name, retired.type, _final(d), "copy").apply()

    return Migration(
        up=lambda s: _contract_up(s, d),
        down=down,
        validate=lambda: _validate(d),
        phase=_step(d, "contract", "swap"),
    )


def _lossy_contract_phase(d: _Declared) -> Migration:
    """_lossy_contract_phase drops an old column whose values the backfill did not carry over whole."""
    return Migration(
        up=lambda s: _contract_up(s, d),
        irreversible=(
            f"{_quoted(d, _final(d))} was filled through {d.fn}, which loses what the old column "
            "held, so the values contract drops cannot be rebuilt from it"
        ),
        validate=lambda: _validate(d),
        phase=_step(d, "contract", "swap"),
    )
