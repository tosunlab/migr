"""Test support: a recording Schema built over migr.builder, for tests of what chains emit."""

from __future__ import annotations

import os
from typing import Optional

from migr.builder import (
    extension_chain,
    new_builder,
    new_table_chain,
    sequence_chain,
    statements_chain,
    table_chain,
    view_chain,
)
from migr.operation import CreateTable, document_of, encode

HERE = os.path.dirname(os.path.abspath(__file__))

REPO = os.path.normpath(os.path.join(HERE, "..", "..", ".."))


class _Result:
    """_Result carries a query or exec answer the way a migration reads it, by attribute."""

    def __init__(self, **fields: object) -> None:
        self.__dict__.update(fields)


class RecordingSchema:
    """RecordingSchema is a Schema that keeps the operations a migration emits through it."""

    def __init__(
        self,
        reads: Optional[list] = None,
        writes: Optional[list] = None,
        mode: str = "apply",
        direction: str = "up",
    ) -> None:
        self.emitted: list = []
        self.warnings: list[str] = []
        self.mode = mode
        self.direction = direction
        self.planning = mode == "plan"
        self._reads = reads or []
        self._writes = writes or []

    def _sink(self, ops: list) -> None:
        self.emitted.extend(ops)

    def _open(self, subject: str, name: str):
        return new_builder(self._sink, subject, name)

    def table(self, name: str):
        """Opens a change to an existing table."""
        return table_chain(self._open(f'table "{name}"', name))

    def create_table(self, name: str):
        """Opens a table being created, which states its key inline."""
        build = self._open(f'table "{name}"', name)
        op = CreateTable(table=name, columns=[])
        build.add(op)
        return new_table_chain(build, op)

    def view(self, name: str):
        """Opens a change to a view."""
        return view_chain(self._open(f'view "{name}"', name))

    def sequence(self, name: str):
        """Opens a change to a stand-alone sequence."""
        return sequence_chain(self._open(f'sequence "{name}"', name))

    def extension(self, name: str):
        """Opens a change to a database extension."""
        return extension_chain(self._open(f'extension "{name}"', name))

    def raw(self, driver: str, sql: str):
        """Opens raw statements addressed to one engine by name."""
        return statements_chain(self._open("raw statements", "")).raw(driver, sql)

    def apply(self, *ops) -> None:
        """Emits operations directly, as Schema.apply does."""
        self._sink(list(ops))

    def query(self, sql: str, *args: str) -> _Result:
        """Runs a read, answered from the recorded reads this run was given."""
        for read in self._reads:
            if read["sql"] == sql:
                return _Result(columns=read["columns"], rows=read["rows"])
        return _Result(columns=[], rows=[])

    def exec(self, sql: str, *args: str) -> _Result:
        """Runs one statement the IR cannot express, answered from the recorded writes."""
        for write in self._writes:
            if write["sql"] == sql:
                return _Result(rows_affected=write.get("rowsAffected", "0"), executed=True)
        return _Result(rows_affected="0", executed=True)

    def capability(self, op) -> _Result:
        """Reports a neutral verdict, which these tests do not branch on."""
        return _Result(support="native", lock="lock_free", strategy=None, reason=None)

    def info(self) -> _Result:
        """Reports neutral facts about the run."""
        return _Result(
            database="default",
            driver="postgres",
            server="",
            transactional_ddl=True,
            mode=self.mode,
        )

    def log(self, level: str, message: str, fields: Optional[dict] = None) -> None:
        """Keeps a warn line so the expand tests can assert what an unsafe step warns."""
        if level == "warn":
            self.warnings.append(message)


def documents(schema: RecordingSchema) -> list[str]:
    """documents renders the operations a run emitted as the canonical bytes each carries."""
    return [encode(op) for op in schema.emitted]


def canonical(entry: dict) -> str:
    """canonical renders one fixture operation as the canonical bytes an SDK must emit for it."""
    from migr.operation import decode

    return encode(decode(entry))


def canonical_document(entry: dict) -> dict:
    """canonical_document reads a fixture operation back as the document an SDK emits for it."""
    from migr.operation import decode

    return document_of(decode(entry))
