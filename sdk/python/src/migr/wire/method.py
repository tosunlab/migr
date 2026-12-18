"""The methods docs/protocol.md defines, spelled as it spells them.

Every method is a request except the two section 2.4 names, because a caller that does not wait cannot
know whether the work happened. host.* is reserved to the runtime-to-engine direction permanently: a
runtime never serves one and the engine never sends one (section 5.1).
"""

from __future__ import annotations

PROTOCOL_VERSION = 1
"""PROTOCOL_VERSION is the version of this protocol the SDK speaks, which section 10.1 describes."""

IR_VERSION = 4
"""IR_VERSION is the newest Operation IR version this SDK emits; an engine stating an older one still runs it."""

INITIALIZE = "initialize"
MIGRATION_DISCOVER = "migration.discover"
MIGRATION_EXECUTE = "migration.execute"
MIGRATION_VALIDATE = "migration.validate"
SCHEMA_DECLARE = "schema.declare"
SHUTDOWN = "shutdown"

CANCEL = "$/cancel"

HOST_SCHEMA_APPLY = "host.schema.apply"
HOST_DB_QUERY = "host.db.query"
HOST_DB_EXEC = "host.db.exec"
HOST_CAPABILITY_GET = "host.capability.get"
HOST_INFO = "host.info"
HOST_LOG = "host.log"

ENGINE_METHODS: tuple[str, ...] = (
    INITIALIZE,
    MIGRATION_DISCOVER,
    MIGRATION_EXECUTE,
    MIGRATION_VALIDATE,
    SCHEMA_DECLARE,
    SHUTDOWN,
)

HOST_METHODS: tuple[str, ...] = (
    HOST_SCHEMA_APPLY,
    HOST_DB_QUERY,
    HOST_DB_EXEC,
    HOST_CAPABILITY_GET,
    HOST_INFO,
    HOST_LOG,
)

NOTIFICATIONS: tuple[str, ...] = (CANCEL, HOST_LOG)

METHODS: tuple[str, ...] = (*ENGINE_METHODS, CANCEL, *HOST_METHODS)


def notifies(method: str) -> bool:
    """notifies reports whether a method may be sent without an id rather than as a request."""
    return method in NOTIFICATIONS


def describe_notifications() -> str:
    """describe_notifications names the notification set for a message a human reads."""
    return " and ".join(NOTIFICATIONS)
