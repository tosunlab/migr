"""Reading an imported module as the migration its filename names.

This is the runtime half of the contract. A Python migration is a module checked by nothing, and the
module-level-names style is unconstrainable by any type, since nothing relates one attribute of a module
to another. So every rule migration.ts states is stated again here.

It takes a mapping of a module's attributes rather than a path: importing files is the directory
loader's job, and keeping that out means all of this is testable with no import, no process, and no
filesystem.
"""

from __future__ import annotations

import dataclasses
from dataclasses import dataclass
from typing import Any, Callable, Mapping, Sequence

from .check import js_blank
from .error import MigrationError
from .migration import Migration, Phase, SHADOW_TABLE
from .name import is_version, parse_name

Declaration = Callable[[Any], None]
"""Declaration describes part of the desired schema, emitting through the Schema it is given."""

NAMED = (
    "up",
    "down",
    "validate",
    "dependencies",
    "irreversible",
    "phase",
    "online",
    "replaces",
)
"""NAMED are the module-level names a migration may define one by one, which is one of the two styles."""

WHOLE = "migration"
"""WHOLE is the one name a whole-migration object is assigned to, which is the other style."""


@dataclass(frozen=True)
class Loaded:
    """Loaded is one migration this SDK read, and what its filename says about it."""

    version: str
    name: str
    file: str
    migration: Migration


@dataclass(frozen=True)
class Declared:
    """Declared is one schema declaration this SDK read, and the file it was read from."""

    file: str
    declare: Declaration


def from_module(file: str, namespace: Any) -> Loaded:
    """from_module reads one imported module as the migration its filename names."""
    named = parse_name(file)

    return Loaded(
        version=named.version,
        name=named.name,
        file=named.file,
        migration=_migration_of(file, named.version, namespace),
    )


class Registry:
    """Registry is every migration one loader read, and everything wrong with the set."""

    def __init__(self) -> None:
        self._loaded: dict[str, Loaded] = {}
        self._declared: list[Declared] = []
        self._problems: list[BaseException] = []

    def declare(self, file: str, declaration: Declaration) -> None:
        """declare records one schema declaration, read from a file that is not a migration."""
        self._declared.append(Declared(file=file, declare=declaration))

    def declarations(self) -> list[Declared]:
        """declarations returns the schema declarations read, in file order, or every problem the set has."""
        if self._problems:
            raise _joined(self._problems)

        return list(self._declared)

    def add(self, file: str, namespace: Any) -> None:
        """add reads one imported module, or records the reason it could not be read."""
        try:
            self._record(from_module(file, namespace))
        except Exception as thrown:  # noqa: BLE001 - every problem is collected, not the first
            self._problems.append(_error_of(thrown))

    def refuse(self, problem: BaseException) -> None:
        """refuse records a file that could not even be offered, which is the loader's own to find."""
        self._problems.append(problem)

    def all(self) -> list[Loaded]:
        """all returns what was read, in version order, reporting every problem rather than the first."""
        if self._problems:
            raise _joined(self._problems)

        return sorted(self._loaded.values(), key=lambda entry: entry.version)

    def lookup(self, version: str) -> Loaded | None:
        """lookup returns the migration read under one version, and None when there is none."""
        return self._loaded.get(version)

    def _record(self, entry: Loaded) -> None:
        taken = self._loaded.get(entry.version)

        if taken is not None:
            raise MigrationError(
                "duplicate",
                entry.file,
                f"{taken.file} and {entry.file} both register version {entry.version}",
            )

        self._loaded[entry.version] = entry


def _migration_of(file: str, version: str, namespace: Any) -> Migration:
    """_migration_of reads a module's attributes as a migration, in whichever of the two styles it uses."""
    exported = _record_of(file, namespace)
    named = [member for member in NAMED if exported.get(member) is not None]
    whole = exported.get(WHOLE)

    if whole is not None:
        if named:
            raise MigrationError(
                "ambiguous_module",
                file,
                f"{file} assigns migration and also defines {_listed(named)}, "
                "and a module uses one style or the other",
            )

        return _whole_of(file, version, whole)

    if not named:
        raise MigrationError(
            "no_migration",
            file,
            f"{file} defines no migration: define up on its own "
            f"(with any of {_listed(list(NAMED[1:]))}), or assign migration",
        )

    return _checked(file, version, exported)


def _whole_of(file: str, version: str, whole: Any) -> Migration:
    """_whole_of holds a migration a module built itself to the same rules a named-style one meets."""
    if not isinstance(whole, Migration):
        raise MigrationError(
            "no_migration",
            file,
            f"{file} assigns migration as {_describe_type(whole)}, and a migration is a "
            "replace_column(...) phase or the parts defined on their own",
        )

    _validate_fields(file, version, _fields_of(whole))

    if whole.phase is None or isinstance(whole.phase, Phase):
        return whole

    return dataclasses.replace(whole, phase=_to_phase(whole.phase))


def _checked(file: str, version: str, source: Mapping[str, Any]) -> Migration:
    """_checked holds a module's attributes to every rule the contract states."""
    _validate_fields(file, version, source)

    return Migration(
        up=source["up"],
        down=source.get("down"),
        validate=source.get("validate"),
        dependencies=source.get("dependencies"),
        phase=_to_phase(source.get("phase")),
        online=source.get("online"),
        replaces=source.get("replaces"),
        irreversible=source.get("irreversible"),
    )


def _fields_of(m: Migration) -> dict[str, Any]:
    """_fields_of reads a migration instance's members as the mapping the checks run over."""
    return {
        "up": m.up,
        "down": m.down,
        "validate": m.validate,
        "dependencies": m.dependencies,
        "phase": m.phase,
        "online": m.online,
        "replaces": m.replaces,
        "irreversible": m.irreversible,
    }


def _validate_fields(file: str, version: str, source: Mapping[str, Any]) -> None:
    """_validate_fields holds one migration's members, however they were supplied, to every rule."""
    _check_up(file, source.get("up"))
    _check_optional_function(file, source.get("down"), "down")
    _check_optional_function(file, source.get("validate"), "validate")
    _check_dependencies(file, source.get("dependencies"))
    _check_phase(file, source.get("phase"))
    _check_online(file, source.get("online"))
    _check_replaces(file, version, source.get("replaces"))
    _check_irreversible(file, source.get("irreversible"))
    _check_directions(file, source.get("down"), source.get("irreversible"))


def _to_phase(value: Any) -> Phase | None:
    """_to_phase accepts a phase as a mapping or a Phase, which discover reads the same way."""
    if value is None or isinstance(value, Phase):
        return value

    return Phase(change=value["change"], name=value["name"], after=value.get("after"))


def _check_up(file: str, value: Any) -> None:
    """_check_up refuses a module whose up is missing or is not something that can be run."""
    if value is None:
        raise MigrationError(
            "bad_member",
            file,
            f"{file} defines no up, and up is the one member a migration must have",
        )

    if not callable(value):
        raise MigrationError(
            "bad_member",
            file,
            f"{file} defines up as {_describe_type(value)}, and up is a function",
        )


def _check_optional_function(file: str, value: Any, member: str) -> None:
    """_check_optional_function refuses an optional member that is present as something uncallable."""
    if value is not None and not callable(value):
        raise MigrationError(
            "bad_member",
            file,
            f"{file} defines {member} as {_describe_type(value)}, and {member} is a function",
        )


def _check_dependencies(file: str, value: Any) -> None:
    """_check_dependencies refuses anything but a list of versions, a computation of one included."""
    if value is None:
        return

    if not isinstance(value, list) or any(not isinstance(v, str) for v in value):
        raise MigrationError(
            "bad_member",
            file,
            f"{file} defines dependencies as {_describe_type(value)}, and dependencies is a list of "
            "versions this migration declares, never one it computes",
        )


def _check_phase(file: str, value: Any) -> None:
    """_check_phase refuses a declared step that names no change or no step, or waits on itself."""
    if value is None:
        return

    change, name, after = _phase_members(value)

    if (
        not isinstance(change, str)
        or not isinstance(name, str)
        or (after is not None and not isinstance(after, str))
    ):
        raise MigrationError(
            "bad_member",
            file,
            f"{file} defines phase as {_describe_type(value)}, and phase is a change, a step and the "
            "step it waits on, each a string",
        )

    if js_blank(change) or js_blank(name) or after == name:
        raise MigrationError(
            "bad_member",
            file,
            f"{file} declares the phase {name!r} of {change!r}, and a phase names a change and a step "
            "that waits on another step, never on itself",
        )


def _phase_members(value: Any) -> tuple[Any, Any, Any]:
    """_phase_members reads a phase's three parts, whether it is a Phase or the mapping a module writes."""
    if isinstance(value, Phase):
        return value.change, value.name, value.after

    if isinstance(value, Mapping):
        return value.get("change"), value.get("name"), value.get("after")

    return None, None, None


def _check_online(file: str, value: Any) -> None:
    """_check_online refuses a declared strategy this SDK does not know, which is anything but a shadow table."""
    if value is None or value == SHADOW_TABLE:
        return

    raise MigrationError(
        "bad_member",
        file,
        f"{file} defines online as {_describe_type(value)}, and the one strategy migr knows is "
        f'"{SHADOW_TABLE}"',
    )


def _check_replaces(file: str, version: str, value: Any) -> None:
    """_check_replaces refuses anything but a list of distinct versions, each older than the squash."""
    if value is None:
        return

    if not isinstance(value, list) or any(not isinstance(v, str) for v in value):
        raise MigrationError(
            "bad_member",
            file,
            f"{file} defines replaces as {_describe_type(value)}, and replaces is the list of "
            "versions this squash folded in",
        )

    seen: set[str] = set()

    for folded in value:
        if not is_version(folded):
            raise MigrationError(
                "bad_member", file, f"{file} declares a replacement {folded!r} that is not a version"
            )

        if folded in seen:
            raise MigrationError(
                "bad_member", file, f"{file} declares the replacement {folded!r} twice"
            )

        seen.add(folded)

        if folded >= version:
            raise MigrationError(
                "bad_member",
                file,
                f"{file} declares a replacement {folded!r} that is not older than it",
            )


def _check_irreversible(file: str, value: Any) -> None:
    """_check_irreversible refuses a declaration that is not a reason, a blank one included."""
    if value is None:
        return

    if not isinstance(value, str):
        raise MigrationError(
            "bad_member",
            file,
            f"{file} defines irreversible as {_describe_type(value)}, and irreversible is the reason "
            "a rollback halts with",
        )

    if js_blank(value):
        raise MigrationError(
            "no_reason", file, f"{file} declares itself irreversible and gives no reason"
        )


def _check_directions(file: str, down: Any, irreversible: Any) -> None:
    """_check_directions refuses a migration that both authors an undo and declares it has none."""
    if down is not None and irreversible is not None:
        raise MigrationError(
            "both_directions",
            file,
            f"{file} defines a down and also declares itself irreversible, "
            "and a migration is one or the other",
        )


def _record_of(file: str, namespace: Any) -> Mapping[str, Any]:
    """_record_of refuses a namespace that is not a module's, which nothing could be read from."""
    if not isinstance(namespace, Mapping):
        raise MigrationError(
            "no_migration",
            file,
            f"{file} loaded as {_describe_type(namespace)} rather than as a module",
        )

    return namespace


def _joined(problems: Sequence[BaseException]) -> BaseException:
    """_joined reports every problem found, since one complaint would hide the rest."""
    if len(problems) == 1:
        return problems[0]

    message = "; ".join(str(problem) for problem in problems)

    return ExceptionGroup(message, list(problems))


def _error_of(thrown: BaseException) -> BaseException:
    """_error_of renders whatever was thrown as an error, for the one that is not one."""
    return thrown if isinstance(thrown, Exception) else Exception(str(thrown))


def _describe_type(value: Any) -> str:
    """_describe_type names what a value is, for a message about what it should have been."""
    if value is None:
        return "nothing"

    if isinstance(value, list):
        return "an array"

    if callable(value):
        return "a function"

    if isinstance(value, bool):
        return "a boolean"

    if isinstance(value, str):
        return "a string"

    if isinstance(value, (int, float)):
        return "a number"

    return "an object"


def _listed(members: Sequence[str]) -> str:
    """_listed renders a set of member names the way a sentence carries them."""
    if len(members) < 2:
        return "".join(members)

    return f"{', '.join(members[:-1])} and {members[-1]}"
