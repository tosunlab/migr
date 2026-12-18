"""The migration contract: one required member, and each optional part on its own.

A migration is undone in exactly one of the three ways docs/protocol.md section 7.4 names -- it writes a
down, it declares it has none and says why, or it has neither and the engine derives the inverse. A
migration that both writes a down and declares it has none is refused at load.

Behaviour is a method and a fact is a property. dependencies is a list rather than a method for one
reason: a dependency is declared and never computed, and a method invites the graph that would let
migr plan and migr up order the same migrations differently.
"""

from __future__ import annotations

from dataclasses import dataclass
from typing import TYPE_CHECKING, Callable

if TYPE_CHECKING:
    from .schema import Schema

Up = Callable[["Schema"], None]
"""Up performs the change, emitting operations through the Schema it is given."""

Down = Callable[["Schema"], None]
"""Down undoes what up did, emitting the operations that put the schema back."""

Validate = Callable[[], None]
"""Validate reports what is wrong with this migration, reaching no database."""

Strategy = str
"""Strategy is how a migration runs against a live table rather than as a plain ALTER."""

SHADOW_TABLE: Strategy = "shadow_table"
"""SHADOW_TABLE changes one table through a copy kept current from the replication log."""


@dataclass(frozen=True)
class Phase:
    """Phase is one step of a change carried out across several deploys, as the migration declares it."""

    change: str
    name: str
    after: str | None = None


@dataclass(frozen=True)
class Migration:
    """Migration is one schema change, and up is the only member a migration must have."""

    up: Up
    down: Down | None = None
    validate: Validate | None = None
    dependencies: list[str] | None = None
    phase: Phase | None = None
    online: Strategy | None = None
    replaces: list[str] | None = None
    irreversible: str | None = None


def define_migration(m: Migration) -> Migration:
    """define_migration returns the migration it is given, for symmetry with the other SDKs."""
    return m


Undo = str
"""Undo is how a migration is undone, which docs/protocol.md section 7.4 closes to three answers."""


@dataclass(frozen=True)
class Undone:
    """Undone is which of the three answers a migration gives, and the reason where it declares one."""

    undo: Undo
    reason: str | None = None


def undone(m: Migration) -> Undone:
    """undone reports how a migration is undone, which the session and a test helper both read."""
    reason = declared(m)

    if reason is not None:
        return Undone(undo="declared", reason=reason)

    if authored(m) is not None:
        return Undone(undo="authored")

    return Undone(undo="derived")


def authored(m: Migration) -> Down | None:
    """authored returns the down a migration writes itself, which no derived one replaces."""
    return m.down


def declared(m: Migration) -> str | None:
    """declared returns the reason a migration gives for having no undo, if it gives one."""
    return m.irreversible


def dependencies(m: Migration) -> list[str]:
    """dependencies returns what a migration declares it must follow, which is nothing by default."""
    return m.dependencies if m.dependencies is not None else []


def phase(m: Migration) -> Phase | None:
    """phase returns the step a migration declares itself, if it declares one."""
    return m.phase


def online(m: Migration) -> Strategy | None:
    """online returns how a migration declares it runs against a live table, if it declares that."""
    return m.online


def replaces(m: Migration) -> list[str]:
    """replaces returns the versions a squash declares it folded in, which is nothing by default."""
    return m.replaces if m.replaces is not None else []


def check(m: Migration) -> None:
    """check runs a migration's own validation, which a migration that has none passes."""
    if m.validate is not None:
        m.validate()
