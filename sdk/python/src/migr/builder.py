"""The chains a migration describes a change through, sugar over Schema.apply.

A chain and the operation written out emit the same bytes: nothing is emitted until apply, which
sends the whole chain in one call and empties it, so applying twice does not emit twice. A column is
NOT NULL unless the chain says null, and a new table states its key inline where an existing one
states it as an operation. A change builder delegates to its chain, so its own modifiers are its own
and everything else is the chain's, which is the Go SDK's struct embedding.
"""

from __future__ import annotations

import dataclasses
from typing import Callable, Optional

from .column import Column, Default, Generated
from .define import (
    ColumnsDef,
    ColumnState,
    CommentDef,
    ExtensionDef,
    IndexDef,
    IndexKey,
    SequenceDef,
    ViewDef,
)
from .operation import (
    AddCheck,
    AddColumn,
    AddForeignKey,
    AddIndex,
    AddPrimaryKey,
    AddUnique,
    AlterColumn,
    AlterSequence,
    CreateExtension,
    CreateSequence,
    CopyColumn,
    CreateTable,
    CreateView,
    DataBackfill,
    DataCopy,
    DataTransform,
    DropCheck,
    DropColumn,
    DropExtension,
    DropForeignKey,
    DropIndex,
    DropPrimaryKey,
    DropSequence,
    DropTable,
    DropUnique,
    DropView,
    Operation,
    Raw,
    RenameColumn,
    RenameTable,
    SetComment,
)
from .type import Type

Sink = Callable[[list[Operation]], None]
"""Sink is what a chain hands its operations to, which the window supplies."""

_SEQUENCE_FIELDS = ("start", "increment", "min", "max", "cache", "cycle")


class Builder:
    """Builder accumulates the operations built against one object until apply drains it."""

    def __init__(self, sink: Sink, subject: str, name: str) -> None:
        self.subject = subject
        self.name = name
        self._sink = sink
        self._ops: list[Operation] = []
        self._last = -1

    def add(self, op: Operation) -> int:
        """Appends one operation to what this builder is holding and returns its index."""
        self._ops.append(op)
        self._last = len(self._ops) - 1
        return self._last

    def last(self) -> int:
        """Reports the index of the operation most recently added."""
        return self._last

    def op(self, index: int) -> Operation:
        """Reports the operation held at one index."""
        return self._ops[index]

    def amend(self, index: int, **fields: object) -> None:
        """Replaces one held operation with a copy carrying the given fields."""
        self._ops[index] = dataclasses.replace(self._ops[index], **fields)

    def apply(self) -> None:
        """Emits everything held and empties the builder, so applying twice does not emit twice."""
        sending = self._ops
        self._ops = []
        self._sink(sending)

    def held(self) -> int:
        """Reports how many operations are built and not yet applied."""
        return len(self._ops)


def new_builder(sink: Sink, subject: str, name: str) -> Builder:
    """new_builder opens a builder over one object, which the window holds to having been applied."""
    return Builder(sink, subject, name)


def _index_def(prior: IndexDef | ColumnsDef) -> IndexDef:
    """Reads what a dropped index was as an index definition, a bare column list being one over plain columns."""
    if isinstance(prior, ColumnsDef):
        return IndexDef(columns=prior.columns)

    return prior


def columns(*names: str) -> ColumnsDef:
    """columns names the columns a dropped index, unique constraint, or primary key covered."""
    return ColumnsDef(columns=list(names))


def key(column: str) -> IndexKey:
    """key names a column part of an index key, which an expression index lists among its parts."""
    return IndexKey(column=column)


def expr(expression: str) -> IndexKey:
    """expr names an expression part of an index key, written in the engine's own SQL."""
    return IndexKey(expression=expression)


def _canonicalise_keys(keys: tuple[IndexKey, ...]) -> dict:
    """_canonicalise_keys spells a key of only columns as columns, so every index has one spelling."""
    if any(part.expression is not None for part in keys):
        return {"keys": list(keys)}

    return {"columns": [part.column or "" for part in keys]}


class _Change:
    """A view of its chain that carries its own modifiers, delegating everything else to it."""

    def __init__(self, chain: "TableChain") -> None:
        self._chain = chain
        self._build = chain._build

    def __getattr__(self, name: str) -> object:
        return getattr(self._chain, name)


class TableChain:
    """TableChain is a change to an existing table, built up and then applied in one call."""

    def __init__(self, build: Builder) -> None:
        self._build = build

    @property
    def name(self) -> str:
        """The table these changes act on, which a rename moves."""
        return self._build.name

    def apply(self) -> None:
        """Emits everything built against this table."""
        return self._build.apply()

    def backfill(self, column: str, type: Type, value: Default) -> "TableChain":
        """Fills the NULLs of a column with a literal or a neutral function, and touches nothing else."""
        self._build.add(DataBackfill(table=self._build.name, column=column, type=type, value=value))
        return self

    def transform(self, column: str, type: Type, from_column: str, fn: str) -> "TableChain":
        """Rewrites a column of every row from another column, through a neutral function."""
        self._build.add(
            DataTransform(
                table=self._build.name,
                column=column,
                type=type,
                from_=from_column,
                function=fn,
            )
        )
        return self

    def copy_into(self, to: str, *copy_columns: object) -> "TableChain":
        """Inserts every row of this table into another, column by named column."""
        self._build.add(
            DataCopy(from_=self._build.name, to=to, columns=[_copy_column(c) for c in copy_columns])
        )
        return self

    def comment(self, text: str) -> "CommentChange":
        """Sets or replaces the table's own comment, which was or was_none makes reversible."""
        return self._comment_change(comment=text)

    def comment_column(self, column: str, text: str) -> "CommentChange":
        """Sets or replaces a column's comment, which was or was_none makes reversible."""
        return self._comment_change(column=column, comment=text)

    def uncomment(self) -> "CommentChange":
        """Removes the table's own comment, which was or was_none makes reversible."""
        return self._comment_change()

    def uncomment_column(self, column: str) -> "CommentChange":
        """Removes a column's comment, which was or was_none makes reversible."""
        return self._comment_change(column=column)

    def _comment_change(
        self, column: Optional[str] = None, comment: Optional[str] = None
    ) -> "CommentChange":
        index = self._build.add(SetComment(table=self._build.name, column=column, comment=comment))
        return CommentChange(self, index)

    def drop(self) -> "Recorded":
        """Removes the table and everything in it, which was makes reversible."""
        index = self._build.add(DropTable(table=self._build.name))
        return Recorded(self, lambda prior: self._build.amend(index, from_=prior))

    def rename_to(self, to: str) -> "TableChain":
        """Renames the table, and every later change in the chain names it by its new name."""
        self._build.add(RenameTable(from_=self._build.name, to=to))
        self._build.name = to
        return self

    def add_column(self, name: str, type: Type) -> "ColumnChange":
        """Adds a column, which is NOT NULL unless the chain says null."""
        column = Column(name=name, type=type)
        self._build.add(AddColumn(table=self._build.name, column=column))
        return ColumnChange(self, column)

    def drop_column(self, name: str) -> "Recorded":
        """Removes a column and the data it holds, which was makes reversible."""
        index = self._build.add(DropColumn(table=self._build.name, column=name))
        return Recorded(self, lambda prior: self._build.amend(index, from_=prior))

    def rename_column(self, from_column: str, to: str) -> "TableChain":
        """Renames a column, preserving its data."""
        self._build.add(RenameColumn(table=self._build.name, from_=from_column, to=to))
        return self

    def alter_column(self, name: str) -> "AlterChange":
        """Changes a column's type, nullability, or default; at least one is required."""
        index = self._build.add(AlterColumn(table=self._build.name, column=name))
        return AlterChange(self, index)

    def add_index(self, name: str, *over: str) -> "IndexChange":
        """Creates an index over the given columns, which where and unique qualify."""
        index = self._build.add(AddIndex(table=self._build.name, name=name, columns=list(over)))
        return IndexChange(self, index)

    def add_index_on(self, name: str, *keys: IndexKey) -> "IndexChange":
        """Creates an index over key parts, each key or expr, which where and unique qualify."""
        index = self._build.add(
            AddIndex(table=self._build.name, name=name, **_canonicalise_keys(keys))
        )
        return IndexChange(self, index)

    def drop_index(self, name: str) -> "Recorded":
        """Removes an index, which was makes reversible."""
        index = self._build.add(DropIndex(table=self._build.name, name=name))
        return Recorded(self, lambda prior: self._build.amend(index, from_=_index_def(prior)))

    def add_foreign_key(
        self,
        name: str,
        columns: list[str],
        references_table: str,
        references_columns: list[str],
    ) -> "ForeignKeyChange":
        """References another table's columns, which on_delete and on_update qualify."""
        index = self._build.add(
            AddForeignKey(
                table=self._build.name,
                name=name,
                columns=columns,
                references_table=references_table,
                references_columns=references_columns,
            )
        )
        return ForeignKeyChange(self, index)

    def drop_foreign_key(self, name: str) -> "Recorded":
        """Removes a foreign key, which was makes reversible."""
        index = self._build.add(DropForeignKey(table=self._build.name, name=name))
        return Recorded(self, lambda prior: self._build.amend(index, from_=prior))

    def add_unique(self, name: str, *over: str) -> "TableChain":
        """Adds a unique constraint over the given columns."""
        self._build.add(AddUnique(table=self._build.name, name=name, columns=list(over)))
        return self

    def drop_unique(self, name: str) -> "Recorded":
        """Removes a unique constraint, which was makes reversible."""
        index = self._build.add(DropUnique(table=self._build.name, name=name))
        return Recorded(self, lambda prior: self._build.amend(index, from_=prior))

    def add_check(self, name: str, expression: str) -> "TableChain":
        """Adds a check constraint whose expression is engine SQL and does not port."""
        self._build.add(AddCheck(table=self._build.name, name=name, expression=expression))
        return self

    def drop_check(self, name: str) -> "Recorded":
        """Removes a check constraint, which was makes reversible."""
        index = self._build.add(DropCheck(table=self._build.name, name=name))
        return Recorded(self, lambda prior: self._build.amend(index, from_=prior))

    def add_primary_key(self, name: str, *over: str) -> "TableChain":
        """Keys a table that already exists; a new table states its key inline."""
        self._build.add(AddPrimaryKey(table=self._build.name, name=name, columns=list(over)))
        return self

    def drop_primary_key(self, name: str) -> "Recorded":
        """Removes a table's primary key, which was makes reversible."""
        index = self._build.add(DropPrimaryKey(table=self._build.name, name=name))
        return Recorded(self, lambda prior: self._build.amend(index, from_=prior))


def _copy_column(value: object) -> CopyColumn:
    """_copy_column reads a CopyColumn from one, or from a dict keyed as the IR keys it."""
    if isinstance(value, CopyColumn):
        return value

    return CopyColumn(from_=value["from"], to=value["to"])


class Recorded(_Change):
    """Recorded is a change that may record what it replaced, so that a rollback can restore it."""

    def __init__(self, chain: TableChain, record: Callable[[object], None]) -> None:
        super().__init__(chain)
        self._record = record

    def was(self, prior: object) -> TableChain:
        """Records what the operation replaced; without it the operation cannot be undone."""
        self._record(prior)
        return self._chain


class CommentChange(_Change):
    """CommentChange is a comment being set or removed, and what it may record about the prior one."""

    def __init__(self, chain: TableChain, index: int) -> None:
        super().__init__(chain)
        self._index = index

    def was(self, prior: str) -> TableChain:
        """Records the comment this change replaced, without which it cannot be undone."""
        self._build.amend(self._index, from_=CommentDef(comment=prior))
        return self._chain

    def was_none(self) -> TableChain:
        """Records that there was no comment before, which is what inverts setting one."""
        self._build.amend(self._index, from_=CommentDef())
        return self._chain


class IndexChange(_Change):
    """IndexChange is an index being added, and the predicate and uniqueness it may carry."""

    def __init__(self, chain: TableChain, index: int) -> None:
        super().__init__(chain)
        self._index = index

    def where(self, predicate: str) -> "IndexChange":
        """Makes the index partial, covering only the rows its predicate (engine SQL) selects."""
        self._build.amend(self._index, where=predicate)
        return self

    def unique(self) -> "IndexChange":
        """Makes the index reject duplicates, which over plain columns covering every row is add_unique."""
        self._build.amend(self._index, unique=True)
        return self


class ColumnChange(_Change):
    """ColumnChange is a column being added to an existing table, and the modifiers it accepts."""

    def __init__(self, chain: TableChain, column: Column) -> None:
        super().__init__(chain)
        self._column = column

    def null(self) -> "ColumnChange":
        """Makes the column accept no value, which a column does not by default."""
        self._column.nullable = True
        return self

    def not_null(self) -> "ColumnChange":
        """Makes the column require a value, which is what an unqualified column already is."""
        self._column.nullable = False
        return self

    def default(self, value: Default) -> "ColumnChange":
        """Gives the column a default, built with literal or call."""
        self._column.default = value
        return self

    def commented(self, text: str) -> "ColumnChange":
        """Gives the added column its own comment, carried inline rather than as a later set_comment."""
        self._column.comment = text
        return self

    def generated_stored(self, expression: str) -> "ColumnChange":
        """Computes the column from engine SQL and keeps the value with the row."""
        self._column.generated = Generated(expression=expression, storage="stored")
        return self

    def generated_virtual(self, expression: str) -> "ColumnChange":
        """Computes the column from engine SQL on every read and keeps nothing."""
        self._column.generated = Generated(expression=expression, storage="virtual")
        return self

    def identity(self) -> "ColumnChange":
        """Numbers the column from a counter, keeping a value an insert gives and assigning one it omits."""
        self._column.identity = "by_default"
        return self

    def identity_always(self) -> "ColumnChange":
        """Numbers the column from a counter and refuses a value an insert gives, which PostgreSQL alone enforces."""
        self._column.identity = "always"
        return self


class AlterChange(_Change):
    """AlterChange is a change to an existing column, and what it may record about the prior state."""

    def __init__(self, chain: TableChain, index: int) -> None:
        super().__init__(chain)
        self._index = index

    def type(self, of: Type) -> "AlterChange":
        """Changes the column's logical type, which is the change that may lose data."""
        self._build.amend(self._index, type=of)
        return self

    def null(self) -> "AlterChange":
        """Makes the column accept no value."""
        self._build.amend(self._index, nullable=True)
        return self

    def not_null(self) -> "AlterChange":
        """Makes the column require a value."""
        self._build.amend(self._index, nullable=False)
        return self

    def default(self, value: Default) -> "AlterChange":
        """Gives the column a default, built with literal or call."""
        self._build.amend(self._index, default=value)
        return self

    def drop_default(self) -> "AlterChange":
        """Removes the column's existing default, which an absent default would not."""
        self._build.amend(self._index, drop_default=True)
        return self

    def _prior(self) -> ColumnState:
        current = self._build.op(self._index).from_
        if current is None:
            current = ColumnState()
            self._build.amend(self._index, from_=current)
        return current

    def was_type(self, of: Type) -> "AlterChange":
        """Records the column's prior logical type, without which a retype cannot be undone."""
        self._prior().type = of
        return self

    def was_nullable(self, nullable: bool) -> "AlterChange":
        """Records the column's prior nullability."""
        self._prior().nullable = nullable
        return self

    def was_default(self, value: Default) -> "AlterChange":
        """Records the column's prior default."""
        self._prior().default = value
        return self

    def was_no_default(self) -> "AlterChange":
        """Records that the column had no default, which is what inverts setting one."""
        self._prior().no_default = True
        return self


class ForeignKeyChange(_Change):
    """ForeignKeyChange is a foreign key being added, and the referential actions it may carry."""

    def __init__(self, chain: TableChain, index: int) -> None:
        super().__init__(chain)
        self._index = index

    def on_delete(self, action: str) -> "ForeignKeyChange":
        """Says what happens to a referencing row when its referent is deleted."""
        self._build.amend(self._index, on_delete=action)
        return self

    def on_update(self, action: str) -> "ForeignKeyChange":
        """Says what happens to a referencing row when its referent's key changes."""
        self._build.amend(self._index, on_update=action)
        return self


class NewTable:
    """NewTable is a table being created, with its columns and, optionally, its primary key."""

    def __init__(self, build: Builder, index: int) -> None:
        self._build = build
        self._index = index

    def apply(self) -> None:
        """Emits the table being created."""
        return self._build.apply()

    def column(self, name: str, type: Type) -> "NewColumn":
        """Declares a column, which is NOT NULL unless the chain says null."""
        column = Column(name=name, type=type)
        self._build.op(self._index).columns.append(column)
        return NewColumn(self, column)

    def primary_key(self, *over: str) -> "NewTable":
        """States the new table's key inline, which is how a new table states one."""
        self._build.amend(self._index, primary_key=list(over))
        return self

    def commented(self, text: str) -> "NewTable":
        """Gives the new table its own comment, carried inline rather than as a later set_comment."""
        self._build.amend(self._index, comment=text)
        return self


class NewColumn(NewTable):
    """NewColumn is a column of a table being created, and the modifiers it accepts."""

    def __init__(self, table: NewTable, column: Column) -> None:
        super().__init__(table._build, table._index)
        self._column = column

    def null(self) -> "NewColumn":
        """Makes the column accept no value, which a column does not by default."""
        self._column.nullable = True
        return self

    def not_null(self) -> "NewColumn":
        """Makes the column require a value, which is what an unqualified column already is."""
        self._column.nullable = False
        return self

    def default(self, value: Default) -> "NewColumn":
        """Gives the column a default, built with literal or call."""
        self._column.default = value
        return self

    def commented(self, text: str) -> "NewColumn":
        """Gives the column its own comment, which a created table carries inline."""
        self._column.comment = text
        return self

    def generated_stored(self, expression: str) -> "NewColumn":
        """Computes the column from engine SQL and keeps the value with the row."""
        self._column.generated = Generated(expression=expression, storage="stored")
        return self

    def generated_virtual(self, expression: str) -> "NewColumn":
        """Computes the column from engine SQL on every read and keeps nothing."""
        self._column.generated = Generated(expression=expression, storage="virtual")
        return self

    def identity(self) -> "NewColumn":
        """Numbers the column from a counter, keeping a value an insert gives and assigning one it omits."""
        self._column.identity = "by_default"
        return self

    def identity_always(self) -> "NewColumn":
        """Numbers the column from a counter and refuses a value an insert gives, which PostgreSQL alone enforces."""
        self._column.identity = "always"
        return self


def table_chain(build: Builder) -> TableChain:
    """table_chain opens a chain over a table that already exists."""
    return TableChain(build)


def new_table_chain(build: Builder, op: CreateTable) -> NewTable:
    """new_table_chain opens a chain over a table being created, which states its key inline."""
    return NewTable(build, build.last())


class ViewChain:
    """ViewChain is a change to a view, built up and then applied in one call."""

    def __init__(self, build: Builder) -> None:
        self._build = build

    @property
    def name(self) -> str:
        """The view these changes act on."""
        return self._build.name

    def apply(self) -> None:
        """Emits everything built against this view."""
        return self._build.apply()

    def create(self, query: str) -> "ViewChain":
        """Defines the view, whose query is engine SQL and does not port."""
        self._build.add(CreateView(view=self._build.name, query=query))
        return self

    def replace(self, query: str) -> "ViewRecord":
        """Overwrites an existing view, which was makes reversible."""
        index = self._build.add(CreateView(view=self._build.name, query=query, or_replace=True))
        return ViewRecord(self, index)

    def drop(self) -> "ViewRecord":
        """Removes the view, which was makes reversible."""
        index = self._build.add(DropView(view=self._build.name))
        return ViewRecord(self, index)


class ViewRecord:
    """ViewRecord is a view change that may record the query it replaced."""

    def __init__(self, chain: ViewChain, index: int) -> None:
        self._chain = chain
        self._build = chain._build
        self._index = index

    def __getattr__(self, name: str) -> object:
        return getattr(self._chain, name)

    def was(self, query: str) -> ViewChain:
        """Records the query the view was defined by; without it the change cannot be undone."""
        self._build.amend(self._index, from_=ViewDef(query=query))
        return self._chain


def view_chain(build: Builder) -> ViewChain:
    """view_chain opens a chain over a view."""
    return ViewChain(build)


class SequenceChain:
    """SequenceChain is a change to a stand-alone sequence, built up and then applied in one call."""

    def __init__(self, build: Builder) -> None:
        self._build = build

    @property
    def name(self) -> str:
        """The sequence these changes act on."""
        return self._build.name

    def apply(self) -> None:
        """Emits everything built against this sequence."""
        return self._build.apply()

    def create(self, defn: SequenceDef) -> "SequenceChain":
        """Defines how the sequence counts, an attribute left out taking its neutral default."""
        self._build.add(CreateSequence(sequence=self._build.name, **_sequence_fields(defn)))
        return self

    def alter(self, defn: SequenceDef) -> "SequenceRecord":
        """Restates how the sequence counts, leaving the value it reached, which was makes reversible."""
        index = self._build.add(AlterSequence(sequence=self._build.name, set=defn))
        return SequenceRecord(self, index)

    def drop(self) -> "SequenceRecord":
        """Removes the sequence, and with it the value it reached, which was makes reversible."""
        index = self._build.add(DropSequence(sequence=self._build.name))
        return SequenceRecord(self, index)


def _sequence_fields(defn: object) -> dict:
    """_sequence_fields spreads a sequence definition into the create's own attributes."""
    if isinstance(defn, dict):
        return {k: v for k, v in defn.items() if v is not None}

    return {f: getattr(defn, f) for f in _SEQUENCE_FIELDS if getattr(defn, f) is not None}


class SequenceRecord:
    """SequenceRecord is a sequence change that may record how the sequence counted before it."""

    def __init__(self, chain: SequenceChain, index: int) -> None:
        self._chain = chain
        self._build = chain._build
        self._index = index

    def __getattr__(self, name: str) -> object:
        return getattr(self._chain, name)

    def was(self, prior: SequenceDef) -> SequenceChain:
        """Records how the sequence counted before this change; without it it cannot be undone."""
        self._build.amend(self._index, from_=prior)
        return self._chain


def sequence_chain(build: Builder) -> SequenceChain:
    """sequence_chain opens a chain over a stand-alone sequence."""
    return SequenceChain(build)


class ExtensionChain:
    """ExtensionChain is a change to a database extension, built up and then applied in one call."""

    def __init__(self, build: Builder) -> None:
        self._build = build

    @property
    def name(self) -> str:
        """The extension these changes act on."""
        return self._build.name

    def apply(self) -> None:
        """Emits everything built against this extension."""
        return self._build.apply()

    def create(self) -> "ExtensionChain":
        """Installs the extension at the version the server installs by default."""
        self._build.add(CreateExtension(extension=self._build.name))
        return self

    def create_version(self, version: str) -> "ExtensionChain":
        """Installs the extension at the version named, rather than the server's default."""
        self._build.add(CreateExtension(extension=self._build.name, version=version))
        return self

    def drop(self) -> "ExtensionRecord":
        """Removes the extension, and with it everything it installed, which was makes reversible."""
        index = self._build.add(DropExtension(extension=self._build.name))
        return ExtensionRecord(self, index)


class ExtensionRecord:
    """ExtensionRecord is an extension change that may record the version it was installed at before."""

    def __init__(self, chain: ExtensionChain, index: int) -> None:
        self._chain = chain
        self._build = chain._build
        self._index = index

    def __getattr__(self, name: str) -> object:
        return getattr(self._chain, name)

    def was(self, version: str) -> ExtensionChain:
        """Records the version the extension was installed at; without it the drop cannot be undone."""
        self._build.amend(self._index, from_=ExtensionDef(version=version))
        return self._chain

    def was_default(self) -> ExtensionChain:
        """Records that the extension was installed at the server's default version, which drop can undo."""
        self._build.amend(self._index, from_=ExtensionDef())
        return self._chain


def extension_chain(build: Builder) -> ExtensionChain:
    """extension_chain opens a chain over a database extension."""
    return ExtensionChain(build)


class Statements:
    """Statements are raw statements addressed to one engine by name, the IR's escape hatch."""

    def __init__(self, build: Builder) -> None:
        self._build = build
        self._last: Optional[int] = None

    def apply(self) -> None:
        """Emits every statement built here."""
        return self._build.apply()

    def raw(self, driver: str, sql: str) -> "Statements":
        """Adds one more statement, in the named engine's own dialect."""
        self._last = self._build.add(Raw(driver=driver, sql=sql))
        return self

    def no_transaction(self) -> "Statements":
        """Declares that the statement just added cannot run inside a transaction."""
        if self._last is not None:
            self._build.amend(self._last, no_transaction=True)
        return self


def statements_chain(build: Builder) -> Statements:
    """statements_chain opens a chain of raw statements, each addressed to one engine by name."""
    return Statements(build)
