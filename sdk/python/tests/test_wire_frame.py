"""docs/protocol.md sections 2.2, 2.3, and 2.6: the line is the frame, the frame is bounded, and a line
that cannot be framed ends the session rather than being skipped.
"""

import re
import unittest
from typing import Iterable, Iterator

from migr.wire.code import INVALID_REQUEST, PARSE_ERROR, ProtocolError
from migr.wire.frame import MAX_LINE, new_reader, new_writer, refuse, render
from migr.wire.message import notification, request, response


def _bytes(*chunks: object) -> Iterator[bytes]:
    """_bytes hands a reader one stream of chunks, which is what a pipe delivers."""
    for chunk in chunks:
        yield chunk.encode("utf-8") if isinstance(chunk, str) else chunk


def read(*chunks: object) -> list[dict]:
    """read takes every message one stream carries, which is what a session's loop does."""
    reader = new_reader(_bytes(*chunks))
    found: list[dict] = []

    while True:
        m = reader.read()

        if m is None:
            return found

        found.append(m)


def refusal_of(source: Iterable[bytes]) -> ProtocolError:
    """refusal_of reads one source expected to end the session, returning what ended it."""
    reader = new_reader(source)

    try:
        while reader.read() is not None:
            pass
    except ProtocolError as thrown:
        return thrown

    raise AssertionError("the stream was read to the end")


def refusal(*chunks: object) -> ProtocolError:
    """refusal reads a stream expected to end the session, returning what ended it."""
    return refusal_of(_bytes(*chunks))


class FrameTest(unittest.TestCase):
    def test_line_is_the_frame(self) -> None:
        one = '{"jsonrpc":"2.0","id":1,"method":"shutdown","params":{}}'
        two = '{"jsonrpc":"2.0","id":2,"method":"shutdown","params":{}}'

        self.assertEqual([m["id"] for m in read(f"{one}\n{two}\n")], [1, 2])
        self.assertEqual(
            [m["id"] for m in read(one[:10], one[10:], "\n", f"{two}\n")], [1, 2]
        )

    def test_carriage_return_and_empty_line(self) -> None:
        found = read(
            '{"jsonrpc":"2.0","id":1,"method":"shutdown","params":{}}\r\n',
            "\n",
            "\r\n",
            '{"jsonrpc":"2.0","id":2,"method":"shutdown","params":{}}\n',
        )

        self.assertEqual([m["id"] for m in found], [1, 2])

    def test_byte_order_mark(self) -> None:
        refused = refusal(
            b"\xef\xbb\xbf" + b'{"jsonrpc":"2.0","id":1,"method":"shutdown","params":{}}\n'
        )

        self.assertEqual(refused.code, PARSE_ERROR)
        self.assertRegex(refused.message, "byte-order mark")

    def test_invalid_utf8(self) -> None:
        refused = refusal(b"\x7b\xff\xfe\x7d\x0a")

        self.assertEqual(refused.code, PARSE_ERROR)
        self.assertRegex(refused.message, "not valid UTF-8")

    def test_refused_at_budget(self) -> None:
        offered = 0

        def source() -> Iterator[bytes]:
            nonlocal offered
            while offered < 64:
                offered += 1
                yield b" " * (1 << 20)

        refused = refusal_of(source())

        self.assertEqual(refused.code, PARSE_ERROR)
        self.assertRegex(refused.message, re.compile(f"longer than the {MAX_LINE >> 20} MiB"))
        self.assertLessEqual(offered, (MAX_LINE >> 20) + 1)

    def test_cut_off_line(self) -> None:
        refused = refusal('{"jsonrpc":"2.0","id":1,"method":"shutdown","params":{}}')

        self.assertEqual(refused.code, PARSE_ERROR)
        self.assertRegex(refused.message, "ends without a newline")

    def test_ending_in_whitespace(self) -> None:
        self.assertEqual(
            [m["id"] for m in read('{"jsonrpc":"2.0","id":1,"method":"shutdown","params":{}}\n', " ")],
            [1],
        )

    def test_whitespace_only_line(self) -> None:
        refused = refusal("   \n")

        self.assertEqual(refused.code, PARSE_ERROR)
        self.assertRegex(refused.message, "carries no message")

    def test_reader_is_spent(self) -> None:
        reader = new_reader(
            _bytes("not json\n", '{"jsonrpc":"2.0","id":1,"method":"shutdown","params":{}}\n')
        )

        with self.assertRaisesRegex(ProtocolError, "not JSON"):
            reader.read()
        with self.assertRaisesRegex(ProtocolError, "not JSON"):
            reader.read()

    def test_failure_names_the_line(self) -> None:
        refused = refusal(
            '{"jsonrpc":"2.0","id":1,"method":"shutdown","params":{}}\n', "[1,2]\n"
        )

        self.assertEqual(refused.code, INVALID_REQUEST)
        self.assertRegex(refused.message, "^line 2: ")

    def test_null_id_refusal(self) -> None:
        refused = refusal("not json\n")
        written = refuse(refused)

        self.assertIsNotNone(written)
        assert written is not None
        self.assertIsNone(written["id"])
        self.assertRegex(render(written), r'^\{"jsonrpc":"2\.0","id":null,"error":\{"code":-32700,')
        self.assertIsNone(refuse(Exception("not a protocol failure")))

    def test_writer_one_per_line(self) -> None:
        written: list[str] = []
        writer = new_writer(written.append)

        writer.write(response(1, {}))
        writer.write(notification("host.log", {"level": "info", "message": "x", "fields": {}}))
        writer.write(request(1, "host.info", {}))

        self.assertEqual(
            written,
            [
                '{"jsonrpc":"2.0","id":1,"result":{}}\n',
                '{"jsonrpc":"2.0","method":"host.log","params":{"level":"info","message":"x","fields":{}}}\n',
                '{"jsonrpc":"2.0","id":1,"method":"host.info","params":{}}\n',
            ],
        )
        self.assertTrue(all(line.endswith("\n") for line in written))

    def test_writer_refuses_malformed(self) -> None:
        with self.assertRaisesRegex(ProtocolError, "result and an error"):
            render({"jsonrpc": "2.0", "id": 1, "result": {}, "error": {"code": PARSE_ERROR, "message": "x"}})

        with self.assertRaisesRegex(ProtocolError, r"no data\.slug"):
            render({"jsonrpc": "2.0", "id": 1, "error": {"code": PARSE_ERROR, "message": "x"}})

    def test_writer_keeps_going(self) -> None:
        written: list[str] = []
        writer = new_writer(written.append)

        with self.assertRaises(ProtocolError):
            writer.write({"jsonrpc": "1.0", "id": 1, "result": {}})
        writer.write(response(2, {}))

        self.assertEqual(written, ['{"jsonrpc":"2.0","id":2,"result":{}}\n'])


if __name__ == "__main__":
    unittest.main()
