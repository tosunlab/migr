"""The window a migration acts through, and the chains it describes a change with.

This file declares what one migration.execute carries -- which migration is running, which way, whether
it is a run or a question, and the signal that ends it -- and the six callbacks section 5 defines. It
builds and decodes every one of those payloads itself: the session below it only frames, numbers, and
matches answers, so section 5's shapes sit beside the migration that reads them.

The window takes a Host rather than a stream, so the whole builder and every callback is exercised
against a recording host and no process. The session supplies the real one.

It seals a hole Go has too: a chain built and never applied emits nothing, and a migration that reports
success having changed nothing is the failure docs/ir.md section 3.4 names -- so the window remembers
every chain it handed out and refuses to seal with one left unapplied. The synchronous API has no
second hole: an apply either returns or raises where it is written, never into a future nobody reads.
"""

from __future__ import annotations

import json
from dataclasses import dataclass
from typing import Any, Protocol, Sequence

from .builder import (
    Builder,
    extension_chain,
    new_builder,
    new_table_chain,
    sequence_chain,
    statements_chain,
    table_chain,
    view_chain,
)
from .check import check_all
from .error import OperationError
from .kind import since
from .operation import (
    CreateTable,
    Operation,
    carries_comment,
    carries_generated,
    carries_identity,
    document_of,
    extended_index,
)
from .wire.code import UNSUPPORTED_IR, ProtocolError
from .wire.method import (
    HOST_CAPABILITY_GET,
    HOST_DB_EXEC,
    HOST_DB_QUERY,
    HOST_INFO,
    HOST_LOG,
    HOST_SCHEMA_APPLY,
    IR_VERSION,
)


@dataclass(frozen=True)
class Rows:
    """Rows is what a read returned: every value the server's own text, and None where it was null."""

    columns: list[str]
    rows: list[list[str | None]]


@dataclass(frozen=True)
class Outcome:
    """Outcome is what a migration's own statement changed, and whether it ran at all."""

    rows_affected: str
    executed: bool


@dataclass(frozen=True)
class Verdict:
    """Verdict is what the target engine makes of one operation, on both of section 5's axes at once."""

    support: str
    lock: str
    strategy: str | None = None
    reason: str | None = None


@dataclass(frozen=True)
class Info:
    """Info is the facts about this run a migration may branch on."""

    database: str
    driver: str
    server: str
    transactional_ddl: bool
    mode: str


class Signal(Protocol):
    """Signal is aborted when the engine abandons a request, which every callback refuses after."""

    @property
    def aborted(self) -> bool: ...

    def throw_if_aborted(self) -> None: ...


class Host(Protocol):
    """Host is what a callback goes through: this side's own numbering, framing, and pending table."""

    def call(self, method: str, params: Any, signal: Signal) -> Any:
        """call sends one request and waits for its answer, which the signal abandons."""
        ...

    def notify(self, method: str, params: Any) -> None:
        """notify sends one notification, which nothing answers and nothing waits on."""
        ...


@dataclass(frozen=True)
class Call:
    """Call is what one migration.execute says about itself, which the window reports unchanged."""

    migration: str
    direction: str
    mode: str
    signal: Signal
    ir_version: int | None = None


def operation_since(op: Operation) -> int:
    """operation_since returns the oldest irVersion carrying one operation, which a field can raise."""
    if getattr(op, "op", None) == "raw" and getattr(op, "no_transaction", None) is True:
        return _NO_TRANSACTION_SINCE

    if _raised_to_4(op) != "":
        return _FIELDS_SINCE_4

    return since(op.op)


_NO_TRANSACTION_SINCE = 3
_FIELDS_SINCE_4 = 4


def _raised_to_4(op: Operation) -> str:
    """_raised_to_4 names what an operation of an older kind carries that irVersion 4 added, or nothing."""
    if carries_comment(op):
        return "a comment"

    if extended_index(op):
        return "keys, where or unique"

    if carries_generated(op):
        return "a generated column"

    if carries_identity(op):
        return "an identity column"

    return ""


def _describe_since(op: Operation) -> str:
    """_describe_since names what needs the newer version: the kind, or the kind and the field raising it."""
    if operation_since(op) <= since(op.op):
        return op.op

    what = _raised_to_4(op)

    return f"{op.op} carrying {what}" if what != "" else f"{op.op} carrying no_transaction"


def _carried(ops: Sequence[Operation], stated: int) -> None:
    """_carried refuses an operation newer than the engine stated it reads, before anything is sent."""
    for at, op in enumerate(ops):
        needs = operation_since(op)

        if needs > stated:
            raise ProtocolError(
                UNSUPPORTED_IR,
                f"operation {at + 1} is {_describe_since(op)}, which needs irVersion {needs}, and the "
                f"engine stated {stated} -- upgrade migr to run it",
            )


class Window:
    """Window is the Schema a migration acts through, which the session can close with seal."""

    def __init__(self, call: Call, host: Host) -> None:
        self._call = call
        self._host = host
        self._built: list[Builder] = []
        self._emitted = 0
        self._closed = False

    @property
    def migration(self) -> str:
        """migration is the version this call is running, which every message names it by."""
        return self._call.migration

    @property
    def direction(self) -> str:
        """direction is which way this call is running the migration."""
        return self._call.direction

    @property
    def mode(self) -> str:
        """mode is whether this call runs the migration or asks it, read from this call and no other."""
        return self._call.mode

    @property
    def planning(self) -> bool:
        """planning is whether this call is a question, which no invocation turns into a run."""
        return self._call.mode == "plan"

    @property
    def signal(self) -> Signal:
        """signal is aborted when the engine abandons this request, which every callback refuses after."""
        return self._call.signal

    def _open(self, method: str) -> None:
        if self._closed:
            raise OperationError(
                f"this call has ended, and {method} is no longer valid (docs/protocol.md section 5.1)"
            )

        self._call.signal.throw_if_aborted()

    def _ask(self, method: str, params: Any) -> Any:
        self._open(method)

        return self._host.call(method, params, self._call.signal)

    def _deliver(self, ops: list[Operation]) -> None:
        self._open(HOST_SCHEMA_APPLY)

        if len(ops) == 0:
            return

        stated = self._call.ir_version if self._call.ir_version is not None else IR_VERSION

        _carried(ops, stated)
        check_all(ops)

        recorded = self._host.call(
            HOST_SCHEMA_APPLY,
            {"operations": [document_of(op) for op in ops]},
            self._call.signal,
        )

        if recorded["recorded"] != len(ops):
            raise OperationError(
                f"the host recorded {recorded['recorded']} of the {len(ops)} operations sent"
            )

        self._emitted += len(ops)

    def apply(self, *ops: Operation) -> None:
        """apply emits operations, which the engine records in both modes and compiles for its driver."""
        self._deliver(list(ops))

    def query(self, sql: str, *args: str) -> Rows:
        """query runs this migration's own read, which the host holds to being one, in both modes."""
        answer = self._ask(HOST_DB_QUERY, {"sql": sql, "args": list(args)})

        return Rows(columns=answer["columns"], rows=answer["rows"])

    def exec(self, sql: str, *args: str) -> Outcome:
        """exec sends one statement the IR cannot express, which plan mode records rather than runs."""
        answer = self._ask(HOST_DB_EXEC, {"sql": sql, "args": list(args)})

        return Outcome(rows_affected=answer["rowsAffected"], executed=answer["executed"])

    def capability(self, op: Operation) -> Verdict:
        """capability asks what the target engine makes of an operation, before emitting it."""
        answer = self._ask(HOST_CAPABILITY_GET, {"operation": document_of(op)})

        return Verdict(
            support=answer["support"],
            lock=answer["lock"],
            strategy=answer.get("strategy"),
            reason=answer.get("reason"),
        )

    def info(self) -> Info:
        """info reports the facts about this run a migration may branch on."""
        answer = self._ask(HOST_INFO, {})

        return Info(
            database=answer["database"],
            driver=answer["driver"],
            server=answer["server"],
            transactional_ddl=answer["transactionalDDL"],
            mode=answer["mode"],
        )

    def log(self, level: str, message: str, fields: dict[str, str] | None = None) -> None:
        """log writes one structured line to the engine's own logger, which nothing answers."""
        self._host.notify(
            HOST_LOG, {"level": level, "message": message, "fields": fields or {}}
        )

    def _opened(self, subject: str, name: str) -> Builder:
        build = new_builder(lambda ops: self.apply(*ops), subject, name)
        self._built.append(build)

        return build

    def table(self, name: str) -> Any:
        """table opens a change to an existing table, which its own apply emits."""
        return table_chain(self._opened(f"table {_quote(name)}", name))

    def create_table(self, name: str) -> Any:
        """create_table opens a table being created, which states its key inline (docs/ir.md section 7.2)."""
        op = CreateTable(table=name, columns=[])
        build = self._opened(f"table {_quote(name)}", name)
        build.add(op)

        return new_table_chain(build, op)

    def view(self, name: str) -> Any:
        """view opens a change to a view, which its own apply emits."""
        return view_chain(self._opened(f"view {_quote(name)}", name))

    def sequence(self, name: str) -> Any:
        """sequence opens a change to a stand-alone sequence, which its own apply emits."""
        return sequence_chain(self._opened(f"sequence {_quote(name)}", name))

    def extension(self, name: str) -> Any:
        """extension opens a change to a database extension, which its own apply emits."""
        return extension_chain(self._opened(f"extension {_quote(name)}", name))

    def raw(self, driver: str, sql: str) -> Any:
        """raw opens raw statements addressed to one engine by name, which no other engine will run."""
        return statements_chain(self._opened("raw statements", "")).raw(driver, sql)

    def seal(self) -> int:
        """seal ends the call and reports what it emitted, or what it built and never applied."""
        self._closed = True

        _unapplied(self._built)

        return self._emitted


def _quote(name: str) -> str:
    """_quote renders a name inside a message as the TS SDK does, without ASCII-escaping it."""
    return json.dumps(name, ensure_ascii=False)


Schema = Window
"""Schema is the window a migration acts through, and every callback it may make."""


def new_schema(call: Call, host: Host) -> Window:
    """new_schema opens the window one migration.execute acts through."""
    return Window(call, host)


def _unapplied(built: Sequence[Builder]) -> None:
    """_unapplied reports every change built and never applied, which is a migration that emits nothing."""
    forgotten = [f"{build.held()} to {build.subject}" for build in built if build.held() > 0]

    if forgotten:
        raise OperationError(
            f"changes were built and never applied: {', '.join(forgotten)}"
        )
