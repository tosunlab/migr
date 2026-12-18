"""The parameters and results docs/protocol.md sections 3, 4, and 5 define.

A payload is open where the envelope is closed: an unknown member inside params or result is ignored,
which is section 10.2's compatibility rule and the reason nothing here refuses a member it does not
know. What it does refuse is a payload of the wrong shape, or one missing something required, which
section 7.2 makes -32602.
"""

from __future__ import annotations

import json
from dataclasses import dataclass
from typing import Any, Mapping

from .code import INVALID_PARAMS, ProtocolError

DIRECTIONS = ("up", "down")
"""DIRECTIONS are both directions every migration has."""

MODES = ("apply", "plan")
"""MODES are the two modes section 4 closes migration.execute to."""

LEVELS = ("debug", "info", "warn", "error")
"""LEVELS are the four levels host.log carries, which the engine maps onto its own logger."""


@dataclass(frozen=True)
class Component:
    """Component names one half of what answered the handshake: the language runtime, or the SDK."""

    name: str
    version: str


@dataclass(frozen=True)
class Migrations:
    """Migrations is where the migrations are, and which language they were written in."""

    dir: str
    language: str


@dataclass(frozen=True)
class Database:
    """Database is the target a migration may branch on, which carries no DSN, ever."""

    name: str
    driver: str


@dataclass(frozen=True)
class InitializeParams:
    """InitializeParams is the handshake: every version the engine speaks, and the project it opened."""

    protocol_versions: list[int]
    ir_version: int
    client: Component
    migrations: Migrations
    database: Database


@dataclass(frozen=True)
class ExecuteParams:
    """ExecuteParams names one migration, one direction, and whether this call runs it or asks it."""

    id: str
    direction: str
    mode: str


@dataclass(frozen=True)
class ValidateParams:
    """ValidateParams names the migration whose own check is being run."""

    id: str


@dataclass(frozen=True)
class CancelParams:
    """CancelParams names a request the sender made and is still waiting on."""

    id: int


def read_initialize(params: Any) -> InitializeParams:
    """read_initialize reads the handshake, refusing a payload that could not open a session."""
    held = _object_of(params)
    versions = held.get("protocolVersions")

    if not isinstance(versions, list) or len(versions) == 0:
        raise ProtocolError(INVALID_PARAMS, "protocolVersions must list at least one version")

    return InitializeParams(
        protocol_versions=[_number_of(v, "protocolVersions") for v in versions],
        ir_version=_number_of(held.get("irVersion"), "irVersion"),
        client=_component_of(held.get("client"), "client"),
        migrations=Migrations(
            dir=_string_of(held.get("migrations"), "dir", "migrations.dir"),
            language=_string_of(held.get("migrations"), "language", "migrations.language"),
        ),
        database=Database(
            name=_string_of(held.get("database"), "name", "database.name"),
            driver=_string_of(held.get("database"), "driver", "database.driver"),
        ),
    )


def read_execute(params: Any) -> ExecuteParams:
    """read_execute reads one migration.execute, refusing a call that could not name what it asks for."""
    held = _object_of(params)
    direction = held.get("direction")
    mode = held.get("mode")

    if direction not in DIRECTIONS:
        raise ProtocolError(
            INVALID_PARAMS,
            f"direction must be one of {', '.join(DIRECTIONS)}, and this call carries "
            + json.dumps(direction),
        )

    if mode not in MODES:
        raise ProtocolError(
            INVALID_PARAMS,
            f"mode must be one of {', '.join(MODES)}, and this call carries {json.dumps(mode)}",
        )

    return ExecuteParams(
        id=_required(held.get("id"), "id"), direction=direction, mode=mode
    )


def read_validate(params: Any) -> ValidateParams:
    """read_validate reads one migration.validate, which names the migration to check and nothing else."""
    return ValidateParams(id=_required(_object_of(params).get("id"), "id"))


def read_cancel(params: Any) -> CancelParams | None:
    """read_cancel reads one $/cancel, or nothing, since a notification has no answer to refuse with."""
    if not isinstance(params, Mapping):
        return None

    id = params.get("id")

    if isinstance(id, bool) or not isinstance(id, int):
        return None

    return CancelParams(id=id)


def _object_of(params: Any) -> Mapping[str, Any]:
    """_object_of refuses parameters that are not the object every method's are."""
    if params is None:
        return {}

    if not isinstance(params, Mapping):
        raise ProtocolError(INVALID_PARAMS, "params must be an object")

    return params


def _required(held: Any, named: str) -> str:
    """_required reads a member that must be a non-empty string."""
    if not isinstance(held, str) or held == "":
        raise ProtocolError(INVALID_PARAMS, f"{named} is required")

    return held


def _number_of(held: Any, named: str) -> int:
    """_number_of reads a member that must be a whole number, which the two version lines are."""
    if isinstance(held, bool) or not isinstance(held, int):
        raise ProtocolError(INVALID_PARAMS, f"{named} must be a whole number")

    return held


def _string_of(held: Any, member: str, path: str) -> str:
    """_string_of reads one member of a nested object, naming the path when it is not there."""
    return _required(_object_of(held).get(member), path)


def _component_of(held: Any, path: str) -> Component:
    """_component_of reads a name and a version, which is what both halves of the handshake carry."""
    nested = _object_of(held)

    return Component(
        name=_required(nested.get("name"), f"{path}.name"),
        version=_required(nested.get("version"), f"{path}.version"),
    )
