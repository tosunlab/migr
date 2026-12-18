"""The host a capture stands behind, whose answers are a copy of the engine's rather than an invention.

Every answer here is the one internal/runtime/host gives for the same callback, which is what makes a
capture a statement about a real run. The one callback that differs between the modes differs here too:
host.db.exec is held under plan and answered as performed under apply, and in neither case did a
statement reach a database -- there is none.

Where it deliberately refuses rather than answers: a read, a capability, or a host.info this stage did
not answer. A migration may branch on any of the three, and an empty value answered in place of a
missing one sends it down a branch the test never meant to ask about, which is the failure a capture
exists to catch rather than one it should manufacture.
"""

from __future__ import annotations

from dataclasses import dataclass, field
from typing import Any

from ..schema import Info, Rows, Verdict
from ..wire.method import (
    HOST_CAPABILITY_GET,
    HOST_DB_EXEC,
    HOST_DB_QUERY,
    HOST_INFO,
    HOST_LOG,
    HOST_SCHEMA_APPLY,
)

Document = dict
"""Document is one operation as the engine receives it, which is the IR and nothing around it."""


@dataclass(frozen=True)
class Statement:
    """Statement is one statement a migration sent itself, with whatever it bound to it."""

    sql: str
    args: list[str]


@dataclass(frozen=True)
class Line:
    """Line is one structured line a migration filed on the engine's own logger."""

    level: str
    message: str
    fields: dict[str, str]


@dataclass
class Stage:
    """Stage is what a capture answers a migration's own questions with, and the mode it runs it in."""

    mode: str | None = None
    migration: str | None = None
    reads: dict[str, Rows] | None = None
    affected: dict[str, str] | None = None
    info: Info | None = None
    verdicts: dict[str, Verdict] | None = None


class UnstagedError(Exception):
    """UnstagedError is a question a migration asked that the stage it ran against does not answer."""

    name = "UnstagedError"

    def __init__(self, message: str) -> None:
        super().__init__(f"this capture staged no answer {message}")


@dataclass
class Recording:
    """Recording is the host a capture stands behind, and everything it was asked."""

    stage: Stage
    mode: str
    operations: list[dict[str, Any]] = field(default_factory=list)
    reads: list[Statement] = field(default_factory=list)
    statements: list[Statement] = field(default_factory=list)
    logs: list[Line] = field(default_factory=list)
    _refused: BaseException | None = None

    def refusal(self) -> BaseException | None:
        """refusal reports the first answer this host would not give, whatever the migration made of it."""
        return self._refused

    def _refuse(self, thrown: BaseException):
        if self._refused is None:
            self._refused = thrown

        raise thrown

    def _apply(self, params: Any) -> dict[str, Any]:
        sent = params["operations"]
        self.operations.extend(sent)

        return {"recorded": len(sent)}

    def _query(self, params: Any) -> dict[str, Any]:
        asked = Statement(sql=params["sql"], args=params["args"])
        self.reads.append(asked)

        answer = (self.stage.reads or {}).get(asked.sql)

        if answer is None:
            self._refuse(
                UnstagedError(
                    f"for the read {asked.sql!r}: stage it in reads, so this migration "
                    "branches on what the test meant rather than on an empty result"
                )
            )

        return {"columns": answer.columns, "rows": answer.rows}

    def _exec(self, params: Any) -> dict[str, Any]:
        sent = Statement(sql=params["sql"], args=params["args"])
        self.statements.append(sent)

        if self.mode == "plan":
            return {"rowsAffected": "0", "executed": False}

        return {"rowsAffected": (self.stage.affected or {}).get(sent.sql, "0"), "executed": True}

    def _capability(self, params: Any) -> dict[str, Any]:
        kind = params["operation"]["op"]
        verdict = (self.stage.verdicts or {}).get(kind)

        if verdict is None:
            self._refuse(
                UnstagedError(
                    f"for a capability question about {kind}: stage it in verdicts, since only a "
                    "connected engine knows the answer"
                )
            )

        out: dict[str, Any] = {"support": verdict.support, "lock": verdict.lock}

        if verdict.strategy is not None:
            out["strategy"] = verdict.strategy

        if verdict.reason is not None:
            out["reason"] = verdict.reason

        return out

    def _info(self) -> dict[str, Any]:
        info = self.stage.info

        if info is None:
            self._refuse(
                UnstagedError(
                    "for host.info: stage it in info, since a migration that branches on the driver "
                    "or the server version would otherwise read empty strings"
                )
            )

        return {
            "database": info.database,
            "driver": info.driver,
            "server": info.server,
            "transactionalDDL": info.transactional_ddl,
            "mode": self.mode,
        }

    def call(self, method: str, params: Any, signal: Any = None) -> Any:
        """call answers one callback the way internal/runtime/host would, or refuses an unstaged one."""
        if method == HOST_SCHEMA_APPLY:
            return self._apply(params)

        if method == HOST_DB_QUERY:
            return self._query(params)

        if method == HOST_DB_EXEC:
            return self._exec(params)

        if method == HOST_CAPABILITY_GET:
            return self._capability(params)

        if method == HOST_INFO:
            return self._info()

        raise RuntimeError(f"{method} is not a callback this protocol version defines")

    def notify(self, method: str, params: Any) -> None:
        """notify records a log line, and remembers the first notification that is not one."""
        if method != HOST_LOG:
            if self._refused is None:
                self._refused = RuntimeError(
                    f"{method} is not a notification this protocol version defines"
                )

            return

        self.logs.append(
            Line(level=params["level"], message=params["message"], fields=params["fields"])
        )


def recording(stage: Stage, mode: str) -> Recording:
    """recording builds the host one captured half runs against."""
    return Recording(stage=stage, mode=mode)
