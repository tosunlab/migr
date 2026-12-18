"""The error codes docs/protocol.md section 7 assigns, and the slug every one of them carries.

Section 7.1 admits no exemption: an error carries data.slug, the reserved five included, because the
slug is what the other side branches on and a number is what an implementer writes down wrong. The
slugs here are held to the document's own tables, both ways, by test_wire_protocol.
"""

from __future__ import annotations

from typing import Any, Mapping

PARSE_ERROR = -32700
INVALID_REQUEST = -32600
METHOD_NOT_FOUND = -32601
INVALID_PARAMS = -32602
INTERNAL_ERROR = -32603

UNSUPPORTED_PROTOCOL = -32001
UNSUPPORTED_IR = -32002
SESSION_STATE = -32003
UNKNOWN_MIGRATION = -32010
MIGRATION_FAILED = -32011
NO_DOWN_AUTHORED = -32012
DECLARED_IRREVERSIBLE = -32013
IRREVERSIBLE_OPERATION = -32014

NOT_READ_ONLY = -32020
INVALID_OPERATION = -32021
DATABASE = -32022

CANCELED = -32030

SLUGS: dict[int, str] = {
    PARSE_ERROR: "parse_error",
    INVALID_REQUEST: "invalid_request",
    METHOD_NOT_FOUND: "method_not_found",
    INVALID_PARAMS: "invalid_params",
    INTERNAL_ERROR: "internal_error",
    UNSUPPORTED_PROTOCOL: "unsupported_protocol",
    UNSUPPORTED_IR: "unsupported_ir",
    SESSION_STATE: "session_state",
    UNKNOWN_MIGRATION: "unknown_migration",
    MIGRATION_FAILED: "migration_failed",
    NO_DOWN_AUTHORED: "no_down_authored",
    DECLARED_IRREVERSIBLE: "declared_irreversible",
    IRREVERSIBLE_OPERATION: "irreversible_operation",
    NOT_READ_ONLY: "not_read_only",
    INVALID_OPERATION: "invalid_operation",
    DATABASE: "database",
    CANCELED: "canceled",
}

CODES: tuple[int, ...] = (
    PARSE_ERROR,
    INVALID_REQUEST,
    METHOD_NOT_FOUND,
    INVALID_PARAMS,
    INTERNAL_ERROR,
    UNSUPPORTED_PROTOCOL,
    UNSUPPORTED_IR,
    SESSION_STATE,
    UNKNOWN_MIGRATION,
    MIGRATION_FAILED,
    NO_DOWN_AUTHORED,
    DECLARED_IRREVERSIBLE,
    IRREVERSIBLE_OPERATION,
    NOT_READ_ONLY,
    INVALID_OPERATION,
    DATABASE,
    CANCELED,
)


def slug_of(code: int) -> str | None:
    """slug_of names one code, or reports that this protocol version assigns it nothing."""
    return SLUGS.get(code)


class ProtocolError(Exception):
    """ProtocolError is a JSON-RPC error object, and the failure this side raises for one."""

    code: int
    data: dict[str, Any]

    def __init__(
        self, code: int, message: str, data: Mapping[str, Any] | None = None
    ) -> None:
        super().__init__(message)
        self._message = message
        self.code = code
        self.data = {"slug": slug_of(code) or "unknown", **(dict(data) if data else {})}

    @property
    def message(self) -> str:
        """message is the one-line prose whoever reads the failure can act on."""
        return self._message

    @property
    def slug(self) -> str:
        """slug is what the other side branches on, rather than the number or the prose."""
        return str(self.data["slug"])


def code_of(thrown: object) -> int | None:
    """code_of reports the code a failure carries, and None when it carries none."""
    return thrown.code if isinstance(thrown, ProtocolError) else None
