"""What one half of a migration did, and what undoes the migration it is half of.

A capture runs the half against a recording host, in this process, reaching nothing. It holds the
operations as the documents the engine would have received, and is_ renders what you expected through
the same encoder and compares them -- the method the runtime conformance suite uses, since member order
is part of the IR and an equality that ignores order does not see it.

What reversal does not do is invert anything. All inverses live in the engine, so two SDKs could not
reach two answers for one migration; a copy here would be a third. Whether every operation can be
inverted is the engine's answer, through project().validate().
"""

from __future__ import annotations

import json
from dataclasses import dataclass
from typing import Any, Callable

from ..migration import Migration, undone
from ..operation import Operation, document_of
from ..schema import Call, Rows, Schema, new_schema
from ..session import Signal
from .host import Document, Line, Stage, Statement, UnstagedError, recording

__all__ = [
    "Capture",
    "Document",
    "Line",
    "PLACEHOLDER",
    "Reversed",
    "Stage",
    "Statement",
    "UnstagedError",
    "answer",
    "capture",
    "capture_down",
    "documents",
    "reversal",
]

PLACEHOLDER = "20060102T150405"
"""PLACEHOLDER is the version a capture runs under, a migration handed over as a value having no file."""


@dataclass(frozen=True)
class Capture:
    """Capture is what one half of a migration did: the IR it emitted, and every callback it made."""

    operations: list[dict[str, Any]]
    reads: list[Statement]
    statements: list[Statement]
    logs: list[Line]

    def is_(self, *want: Operation) -> None:
        """is_ holds this capture to having emitted exactly these operations, comparing the documents."""
        got = [json.dumps(document, separators=(",", ":")) for document in self.operations]
        expected = [json.dumps(document, separators=(",", ":")) for document in documents(*want)]

        if got != expected:
            raise AssertionError(
                f"the capture emitted {got}, and the assertion expected {expected}"
            )

    def kinds(self) -> list[str]:
        """kinds names each operation, for an assertion about shape rather than the whole document."""
        return [document["op"] for document in self.operations]


@dataclass(frozen=True)
class Reversed:
    """Reversed is how a migration is undone, and what each half it has emitted."""

    undo: str
    up: Capture
    down: Capture
    reason: str | None = None


def capture(m: Migration, stage: Stage | None = None) -> Capture:
    """capture reports what a migration's up emits, answering whatever the stage answers."""
    return _half(m, stage or Stage(), "up", lambda s: m.up(s))


def capture_down(m: Migration, stage: Stage | None = None) -> Capture:
    """capture_down reports what a migration's own down emits, refusing one that authors none."""
    down = m.down

    if down is None:
        raise RuntimeError(f"this migration authors no down of its own: {_undone_by(m)}")

    return _half(m, stage or Stage(), "down", lambda s: down(s))


def reversal(m: Migration, stage: Stage | None = None) -> Reversed:
    """reversal reports how a migration is undone, capturing every half it has."""
    stage = stage or Stage()
    answer = undone(m)

    up = capture(m, stage)
    down = capture_down(m, stage) if answer.undo == "authored" else _empty()
    problem = _underivable(answer.undo, up.statements)

    if problem is not None:
        raise AssertionError(problem)

    return Reversed(undo=answer.undo, up=up, down=down, reason=answer.reason)


def documents(*ops: Operation) -> list[dict[str, Any]]:
    """documents renders operations as the documents the engine receives, through the SDK's own encoder."""
    return [document_of(op) for op in ops]


def answer(columns: list[str], *rows: list[str | None]) -> Rows:
    """answer builds what a staged read returns, every value being the server's own text."""
    return Rows(columns=list(columns), rows=[list(row) for row in rows])


def _half(
    m: Migration,
    stage: Stage,
    direction: str,
    run: Callable[[Schema], None],
) -> Capture:
    """_half runs one direction against a recording host, and reports everything that host was asked."""
    mode = "plan" if stage.mode == "plan" else "apply"
    host = recording(stage, mode)
    window = new_schema(
        Call(
            migration=stage.migration or PLACEHOLDER,
            direction=direction,
            mode=mode,
            signal=Signal(),
        ),
        host,
    )

    raised_by: BaseException | None = None

    try:
        run(window)
    except Exception as thrown:  # noqa: BLE001 - surfaced after the window is sealed
        raised_by = thrown

    try:
        window.seal()
    except Exception as thrown:  # noqa: BLE001 - the first failure wins
        if raised_by is None:
            raised_by = thrown

    if raised_by is None:
        raised_by = host.refusal()

    if raised_by is not None:
        raise raised_by

    return Capture(
        operations=host.operations, reads=host.reads, statements=host.statements, logs=host.logs
    )


def _empty() -> Capture:
    """_empty is the half a migration does not have, which is a capture of nothing."""
    return Capture(operations=[], reads=[], statements=[], logs=[])


def _underivable(undo: str, held: list[Statement]) -> str | None:
    """_underivable reports the one rollback an SDK can see is impossible, and nothing otherwise."""
    if undo != "derived" or len(held) == 0:
        return None

    return (
        f"this migration authors no down, so the engine derives its inverse -- but its up sends "
        f"{len(held)} statement(s) of its own, the first being {json.dumps(held[0].sql)}, "
        f"and a statement has no inverse to derive. An exec is committed on its own, before "
        f"the transaction the operations run in, and a later failure does not undo it, so the engine "
        f"refuses to derive a down over one -- write a down, or declare the migration irreversible."
    )


def _undone_by(m: Migration) -> str:
    """_undone_by says what undoes a migration that writes no down, which is what to assert instead."""
    answer = undone(m)

    if answer.undo == "declared":
        return f"it declares that it cannot be undone ({answer.reason}), so there is no down to capture"

    return "the engine derives its inverse from whatever its up emits, which is reversal's to report"
