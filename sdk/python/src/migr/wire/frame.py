"""One message per line, under a bounded budget.

docs/protocol.md section 2.3 fixes that budget at 16 MiB and is explicit about when it is enforced: a
line is refused at the budget, never after a delimiter that may never arrive. A reader that accumulates
until it finds a newline has a bound on neither memory nor time, and a peer that opens a line and stops
writing is indistinguishable from one that is merely slow.

Section 2.6 is why this reads rather than recovers. A line that cannot be framed ends the session and
the reader is spent afterwards, because the id is exactly the part that could not be read. One
best-effort error carrying "id": null goes out first.
"""

from __future__ import annotations

import threading
from typing import Any, Callable, Iterable, Iterator, Mapping

from .code import PARSE_ERROR, ProtocolError
from .message import check_slug, decode, encode, refusal, validate

MAX_LINE = 16 << 20
"""MAX_LINE is the longest line a reader accepts, counting the newline that terminates it."""

_NEWLINE = 0x0A
_CARRIAGE_RETURN = 0x0D
_BOM = b"\xef\xbb\xbf"


class Reader:
    """Reader reads one message per line, and is spent the moment it meets a line it cannot frame."""

    def __init__(self, source: Iterable[bytes]) -> None:
        self._chunks: Iterator[bytes] = iter(source)
        self._buf = bytearray()
        self._search_from = 0
        self._ended = False
        self._spent: BaseException | None = None
        self._lines = 0

    def line(self) -> int:
        """line reports how many lines have been read, which is what a failure names."""
        return self._lines

    def read(self) -> dict[str, Any] | None:
        """read returns the next message, None at end of stream, or raises the failure that ended it."""
        if self._spent is not None:
            raise self._spent

        try:
            return self._next()
        except BaseException as thrown:  # noqa: BLE001 - re-raised after attribution
            self._spent = _attribute(thrown, self._lines)
            raise self._spent from None

    def _take(self) -> bytes | None:
        at = self._buf.find(_NEWLINE, self._search_from)

        if at < 0:
            self._search_from = len(self._buf)
            return None

        line = bytes(self._buf[:at])
        del self._buf[: at + 1]
        self._search_from = 0
        self._lines += 1

        return line

    def _fill(self) -> bool:
        try:
            chunk = next(self._chunks)
        except StopIteration:
            self._ended = True
            return False

        self._buf.extend(chunk)

        return True

    def _framed(self) -> bytes | None:
        while True:
            line = self._take()

            if line is not None:
                return line

            if len(self._buf) > MAX_LINE:
                raise _too_long(self._lines + 1)

            if self._ended or not self._fill():
                return self._cut_off(self._lines)

    def _cut_off(self, at: int) -> None:
        rest = bytes(self._buf)
        self._buf = bytearray()
        self._search_from = 0

        if len(rest) == 0 or _blank(rest):
            return None

        raise ProtocolError(
            PARSE_ERROR,
            f"line {at + 1} ends without a newline, so it is a message that was cut off",
        )

    def _message(self, line: bytes) -> dict[str, Any]:
        if _opens_with_bom(line):
            raise ProtocolError(
                PARSE_ERROR,
                f"line {self._lines} opens with a byte-order mark, which no stream here ever carries",
            )

        return decode(_text(line, self._lines))

    def _next(self) -> dict[str, Any] | None:
        while True:
            line = self._framed()

            if line is None:
                return None

            trimmed = _trim_eol(line)

            if len(trimmed) == 0:
                continue

            return self._message(trimmed)


def new_reader(source: Iterable[bytes]) -> Reader:
    """new_reader reads protocol messages from a stream of bytes, one per line."""
    return Reader(source)


class Writer:
    """Writer writes one message per line, flushed, so nothing waits in a buffer for the next one."""

    def __init__(self, send: Callable[[str], None]) -> None:
        self._send = send
        self._lock = threading.Lock()

    def write(self, m: Mapping[str, Any]) -> None:
        """write renders one message, checks everything a sender owes, and writes its line."""
        line = f"{render(m)}\n"

        with self._lock:
            self._send(line)


def new_writer(send: Callable[[str], None]) -> Writer:
    """new_writer writes protocol messages through one sink, one per line and one at a time."""
    return Writer(send)


def render(m: Mapping[str, Any]) -> str:
    """render checks a message against everything a sender owes and returns the bytes of its line."""
    validate(m)
    check_slug(m)

    line = encode(m)

    if "\n" in line or "\r" in line:
        raise ProtocolError(
            PARSE_ERROR,
            "the encoded message carries a newline, which would arrive as two messages",
        )

    if len(line.encode("utf-8")) + 1 > MAX_LINE:
        raise ProtocolError(
            PARSE_ERROR,
            f"the encoded message is past the {MAX_LINE >> 20} MiB one line may be",
        )

    return line


def refuse(thrown: object) -> dict[str, Any] | None:
    """refuse builds the one null-id error section 2.6 permits, or nothing when there is nobody left."""
    return refusal(thrown) if isinstance(thrown, ProtocolError) else None


def _too_long(at: int) -> ProtocolError:
    """_too_long refuses a line at the budget rather than after a delimiter that may never arrive."""
    return ProtocolError(
        PARSE_ERROR,
        f"line {at} is longer than the {MAX_LINE >> 20} MiB one message may be",
    )


def _text(line: bytes, at: int) -> str:
    """_text decodes one line as UTF-8, refusing the bytes section 2.2 rules out rather than replacing them."""
    try:
        return line.decode("utf-8")
    except UnicodeDecodeError as thrown:
        raise ProtocolError(PARSE_ERROR, f"line {at} is not valid UTF-8") from thrown


def _attribute(thrown: BaseException, at: int) -> BaseException:
    """_attribute names the line a failure was found on, keeping the code the decoder chose."""
    if not isinstance(thrown, ProtocolError) or thrown.message.startswith("line "):
        return thrown

    return ProtocolError(thrown.code, f"line {at}: {thrown.message}", thrown.data)


def _trim_eol(line: bytes) -> bytes:
    """_trim_eol drops the terminator, accepting the carriage return section 2.2 never emits."""
    if len(line) > 0 and line[-1] == _CARRIAGE_RETURN:
        return line[:-1]

    return line


def _blank(rest: bytes) -> bool:
    """_blank reports whether what a stream ended with is whitespace rather than a message cut off."""
    return all(byte in (0x20, 0x09, _NEWLINE, _CARRIAGE_RETURN) for byte in rest)


def _opens_with_bom(line: bytes) -> bool:
    """_opens_with_bom reports a line beginning with the byte-order mark no stream here carries."""
    return line[: len(_BOM)] == _BOM
