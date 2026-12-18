"""The envelope: one JSON-RPC 2.0 message, and the bytes it crosses the wire as.

docs/protocol.md fixes the member order of what is emitted, and section 2.6 makes the top level closed:
an unknown member there is -32600, while an unknown member inside params, result, or data is ignored.
That is section 10.2's compatibility rule made structural, and it is what keeps the operations array
inside host.schema.apply byte-identical to the array the checksum covers.

So nothing here passes a parsed object through untouched at the envelope level. decode reads the six
members it knows and refuses a seventh; encode rebuilds the envelope in the documented order and
carries the three payloads exactly as they arrived.

An id is three states, not two: a number, the one null section 2.6 permits for a line that could not
be framed, and absent on the two notifications section 2.4 names. A dict keyed by presence tells them
apart: a key that is set to None is a null id, and a key that is absent is a notification's.
"""

from __future__ import annotations

import json
from typing import Any, Mapping

from ..operation import stringify
from .code import INVALID_REQUEST, PARSE_ERROR, ProtocolError
from .method import describe_notifications, notifies

JSONRPC = "2.0"
"""JSONRPC is the only value the jsonrpc member ever carries, and both sides check it."""

MEMBERS = ("jsonrpc", "id", "method", "params", "result", "error")
"""MEMBERS are the envelope's members, in the order every documented message emits them."""

FAILURE_MEMBERS = ("code", "message", "data")
"""FAILURE_MEMBERS are an error object's members, in the order section 7.1 shows them."""

Message = dict
"""Message is one JSON-RPC 2.0 message: a request, a notification, or a response, keyed by presence."""


def request(id: int, method: str, params: Any) -> dict[str, Any]:
    """request builds a call its sender waits on: a method, an id, and its parameters."""
    return {"jsonrpc": JSONRPC, "id": id, "method": method, "params": params}


def notification(method: str, params: Any) -> dict[str, Any]:
    """notification builds a call nothing answers, which only section 2.4's two methods may be."""
    return {"jsonrpc": JSONRPC, "method": method, "params": params}


def response(id: int, result: Any) -> dict[str, Any]:
    """response builds the successful answer to a request."""
    return {"jsonrpc": JSONRPC, "id": id, "result": result}


def failure(id: int, error: ProtocolError) -> dict[str, Any]:
    """failure builds the failed answer to a request."""
    return {"jsonrpc": JSONRPC, "id": id, "error": _failure_of(error)}


def refusal(error: ProtocolError) -> dict[str, Any]:
    """refusal builds the one null-id error section 2.6 permits, for a line that could not be framed."""
    return {"jsonrpc": JSONRPC, "id": None, "error": _failure_of(error)}


def _failure_of(error: ProtocolError) -> dict[str, Any]:
    """_failure_of renders one raised failure as the error object a response carries."""
    return {"code": error.code, "message": error.message, "data": error.data}


def is_request(m: Mapping[str, Any]) -> bool:
    """is_request reports whether a message is a call its sender is waiting on an answer to."""
    return m.get("method") is not None and isinstance(m.get("id"), int) and not isinstance(
        m.get("id"), bool
    )


def is_notification(m: Mapping[str, Any]) -> bool:
    """is_notification reports whether a message is a call that is never answered."""
    return m.get("method") is not None and "id" not in m


def is_response(m: Mapping[str, Any]) -> bool:
    """is_response reports whether a message answers a request."""
    return "method" not in m


def encode(m: Mapping[str, Any]) -> str:
    """encode renders a message as the bytes of its line, without the newline that terminates it."""
    built: dict[str, Any] = {}

    for member in MEMBERS:
        if member in m:
            held = m[member]
            built[member] = _ordered(held) if member == "error" else held

    return stringify(built)


def _ordered(error: Mapping[str, Any]) -> dict[str, Any]:
    """_ordered rebuilds an error object in the order section 7.1 shows its members."""
    built: dict[str, Any] = {}

    for member in FAILURE_MEMBERS:
        if member in error:
            built[member] = error[member]

    return built


def decode(text: str) -> dict[str, Any]:
    """decode reads one line's text into a message, refusing everything that is not one."""
    parsed = _parse(text)

    if isinstance(parsed, list):
        raise ProtocolError(
            INVALID_REQUEST,
            "a top-level array is not a message, and batch requests are not supported",
        )

    if not isinstance(parsed, dict):
        raise ProtocolError(INVALID_REQUEST, "the line is JSON and is not a message")

    m = _read(parsed)

    validate(m)

    return m


def _parse(text: str) -> Any:
    """_parse reads a line as JSON, which is the one failure section 2.6 calls a parse error."""
    if text.strip() == "":
        raise ProtocolError(PARSE_ERROR, "the line carries no message")

    try:
        return json.loads(text)
    except ValueError as thrown:
        raise ProtocolError(PARSE_ERROR, f"the line is not JSON: {thrown}") from thrown


def _read(envelope: Mapping[str, Any]) -> dict[str, Any]:
    """_read takes the six members the envelope defines, refusing a seventh (section 2.6)."""
    for member in envelope:
        if member not in MEMBERS:
            raise ProtocolError(
                INVALID_REQUEST,
                f"the envelope carries {json.dumps(member)}, which is not a member of a message",
            )

    stated = envelope.get("jsonrpc")

    if not isinstance(stated, str):
        raise ProtocolError(
            INVALID_REQUEST,
            f"a message states jsonrpc {json.dumps(JSONRPC)}, and this line states none",
        )

    m: dict[str, Any] = {"jsonrpc": stated}

    if "id" in envelope:
        m["id"] = _identifier(envelope["id"])

    if "method" in envelope:
        m["method"] = _named(envelope["method"])

    if "params" in envelope:
        m["params"] = envelope["params"]

    if "result" in envelope:
        m["result"] = envelope["result"]

    if "error" in envelope:
        m["error"] = envelope["error"]

    return m


def _named(held: Any) -> str:
    """_named reads a method, which is a string and is one of the reasons a line is not a message."""
    if not isinstance(held, str):
        raise ProtocolError(
            INVALID_REQUEST, "method is a string, and this message carries another"
        )

    return held


def _identifier(held: Any) -> int | None:
    """_identifier reads an id, refusing the strings and floats JSON-RPC allows and this does not."""
    if held is None:
        return None

    if isinstance(held, bool) or not isinstance(held, int):
        raise ProtocolError(
            INVALID_REQUEST,
            f"id is an integer here, and this message carries {json.dumps(held)}",
        )

    return held


def validate(m: Mapping[str, Any]) -> None:
    """validate reports whether a message is one of the three shapes this protocol defines."""
    if m.get("jsonrpc") != JSONRPC:
        raise ProtocolError(
            INVALID_REQUEST,
            f"jsonrpc must be {json.dumps(JSONRPC)}, and this message carries "
            + json.dumps(m.get("jsonrpc")),
        )

    if "method" in m:
        _validate_call(m, m["method"])
        return

    _validate_answer(m)


def _validate_call(m: Mapping[str, Any], method: str) -> None:
    """_validate_call checks a request or a notification, which are told apart by their id alone."""
    if "result" in m or "error" in m:
        raise ProtocolError(
            INVALID_REQUEST,
            f"{json.dumps(method)} carries a result or an error, which only a response does",
        )

    if m.get("id") is None and "id" in m:
        raise ProtocolError(
            INVALID_REQUEST,
            f"{json.dumps(method)} carries a null id, which only the one framing error carries",
        )

    if "id" not in m and not notifies(method):
        raise ProtocolError(
            INVALID_REQUEST,
            f"{json.dumps(method)} has no id, and only {describe_notifications()} "
            "may be sent as a notification",
        )


def _validate_answer(m: Mapping[str, Any]) -> None:
    """_validate_answer checks a response, which carries an id and one of a result and an error."""
    if "id" not in m:
        raise ProtocolError(
            INVALID_REQUEST,
            "a message with no method and no id is not a request, a notification, or a response",
        )

    if "result" in m and "error" in m:
        raise ProtocolError(
            INVALID_REQUEST,
            f"the response to id {m['id']} carries a result and an error, and it carries one or the other",
        )

    if "result" not in m and "error" not in m:
        raise ProtocolError(
            INVALID_REQUEST,
            f"the response to id {m['id']} carries neither a result nor an error",
        )

    if m["id"] is None and m.get("error") is None:
        raise ProtocolError(
            INVALID_REQUEST,
            "a null id answers no request, so it may only carry an error",
        )


def check_slug(m: Mapping[str, Any]) -> None:
    """check_slug reports an error this side is about to write carrying no slug, which section 7.1 requires."""
    if "error" not in m or m.get("error") is None:
        return

    data = m["error"].get("data") if isinstance(m["error"], Mapping) else None
    slug = data.get("slug") if isinstance(data, Mapping) else None

    if not isinstance(slug, str) or slug == "":
        raise ProtocolError(
            INVALID_REQUEST,
            f"error {m['error'].get('code')} carries no data.slug, which docs/protocol.md section 7.1 requires",
        )
