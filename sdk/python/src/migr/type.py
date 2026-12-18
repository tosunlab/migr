"""The eighteen logical types, each of which is its own canonical spelling.

docs/ir.md §5.1 encodes a type as a string rather than as an object, and §5.3 requires that printing
always emit the tight form. So a Type here is that string: what can only be constructed by these
functions can only be spelled one way. A bad type raises where it was written.
"""

from __future__ import annotations

import json
import re

from migr.error import OperationError

Type = str
"""Type is one logical type, always canonically spelled, which each driver maps to a native one."""

TYPE_KINDS: tuple[str, ...] = (
    "text",
    "bool",
    "int16",
    "int32",
    "int64",
    "float32",
    "float64",
    "uuid",
    "json",
    "timestamp",
    "timestamptz",
    "date",
    "time",
    "binary",
    "string",
    "decimal",
    "enum",
    "array",
)
"""TYPE_KINDS names every logical type, in the order docs/ir.md §5.2 declares them."""

MAX_ARRAY_DEPTH = 32
"""MAX_ARRAY_DEPTH bounds array nesting, which §5.4 sets so corrupt input errors rather than recurses."""

_LABEL = re.compile(r"^[A-Za-z0-9_-]+$")
"""_LABEL is the characters an enum label is made of, per docs/ir.md §5.2."""


def _quote(value: str) -> str:
    """_quote renders a value inside a message without letting it be mistaken for the message."""
    return json.dumps(value, ensure_ascii=False)


def _require_whole(value: int, subject: str) -> None:
    """_require_whole reports a parameter that is not a whole number, which no type takes."""
    if not isinstance(value, int) or isinstance(value, bool):
        raise OperationError(f"{subject} must be a whole number, got {value}")


def _require_distinct(values: tuple[str, ...]) -> None:
    """_require_distinct reports an enum naming one label twice, which is two labels or a typo."""
    seen: set[str] = set()

    for value in values:
        if value in seen:
            raise OperationError(f"enum lists {_quote(value)} more than once")

        seen.add(value)


def _depth_of(of: str) -> int:
    """_depth_of counts how deeply a type is already nested in arrays, which §5.4 bounds."""
    depth = 0
    inner = of

    while inner.startswith("array(") and inner.endswith(")"):
        depth += 1
        inner = inner[len("array(") : -1]

    return depth


def _text() -> Type:
    """_text is variable-length text with no declared maximum."""
    return "text"


def _bool() -> Type:
    """_bool is a truth value."""
    return "bool"


def _int16() -> Type:
    """_int16 is a 16-bit signed integer."""
    return "int16"


def _int32() -> Type:
    """_int32 is a 32-bit signed integer."""
    return "int32"


def _int64() -> Type:
    """_int64 is a 64-bit signed integer."""
    return "int64"


def _float32() -> Type:
    """_float32 is a single-precision floating point number."""
    return "float32"


def _float64() -> Type:
    """_float64 is a double-precision floating point number."""
    return "float64"


def _uuid() -> Type:
    """_uuid is a universally unique identifier."""
    return "uuid"


def _json() -> Type:
    """_json is a JSON document the engine stores as one."""
    return "json"


def _timestamp() -> Type:
    """_timestamp is a date and time carrying no zone."""
    return "timestamp"


def _timestamptz() -> Type:
    """_timestamptz is a date and time carrying a zone."""
    return "timestamptz"


def _date() -> Type:
    """_date is a calendar date with no time."""
    return "date"


def _time() -> Type:
    """_time is a time of day with no date."""
    return "time"


def _binary() -> Type:
    """_binary is a string of bytes."""
    return "binary"


def _string(length: int) -> Type:
    """_string is variable-length text with a maximum length of at least one."""
    _require_whole(length, "string length")

    if length < 1:
        raise OperationError(f"string length must be at least 1, got {length}")

    return f"string({length})"


def _decimal(precision: int, scale: int) -> Type:
    """_decimal is an exact numeric of the given precision and scale."""
    _require_whole(precision, "decimal precision")
    _require_whole(scale, "decimal scale")

    if precision < 1:
        raise OperationError(f"decimal precision must be at least 1, got {precision}")

    if scale < 0:
        raise OperationError(f"decimal scale must not be negative, got {scale}")

    if scale > precision:
        raise OperationError(f"decimal scale {scale} exceeds precision {precision}")

    return f"decimal({precision},{scale})"


def _enum(*values: str) -> Type:
    """_enum is one of an ordered list of labels, whose order is part of the type."""
    if len(values) == 0:
        raise OperationError("enum must have at least one label")

    for value in values:
        if not _LABEL.fullmatch(value):
            raise OperationError(
                f"enum label {_quote(value)} carries something other than letters, digits, _ and -"
            )

    _require_distinct(values)

    return f"enum({','.join(values)})"


def _array(of: Type) -> Type:
    """_array is a list whose element is itself a full type."""
    if not isinstance(of, str) or of == "":
        raise OperationError("array must name the type of its elements")

    if _depth_of(of) + 1 > MAX_ARRAY_DEPTH:
        raise OperationError(f"array nesting exceeds the limit of {MAX_ARRAY_DEPTH}")

    return f"array({of})"


class _Types:
    """_Types holds the eighteen logical types, so enum keeps the spelling docs/ir.md gives it."""

    text = staticmethod(_text)
    bool = staticmethod(_bool)
    int16 = staticmethod(_int16)
    int32 = staticmethod(_int32)
    int64 = staticmethod(_int64)
    float32 = staticmethod(_float32)
    float64 = staticmethod(_float64)
    uuid = staticmethod(_uuid)
    json = staticmethod(_json)
    timestamp = staticmethod(_timestamp)
    timestamptz = staticmethod(_timestamptz)
    date = staticmethod(_date)
    time = staticmethod(_time)
    binary = staticmethod(_binary)
    string = staticmethod(_string)
    decimal = staticmethod(_decimal)
    enum = staticmethod(_enum)
    array = staticmethod(_array)


t = _Types()
"""t holds the eighteen logical types, so t.enum keeps the spelling docs/ir.md gives it."""
