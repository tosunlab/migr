"""The envelope is closed and a payload is open, which is docs/protocol.md section 2.6 and 10.2 together.

An unknown member at the top level is -32600; one inside params, result, or data is ignored, because
that is what makes adding a member to a payload a compatible change. And an id is three states, told
apart by key presence.
"""

import unittest

from migr.wire.code import INVALID_REQUEST, PARSE_ERROR, ProtocolError
from migr.wire.message import (
    decode,
    encode,
    failure,
    is_notification,
    is_request,
    is_response,
    notification,
    refusal,
    request,
    response,
)
from migr.wire.method import HOST_SCHEMA_APPLY

LINE_SEPARATOR = chr(0x2028)
PARAGRAPH_SEPARATOR = chr(0x2029)


def refused(line: str) -> ProtocolError:
    """refused decodes a line expected not to be a message, returning what refused it."""
    try:
        decode(line)
    except ProtocolError as thrown:
        return thrown

    raise AssertionError(f"{line} was read as a message")


class MessageTest(unittest.TestCase):
    def test_id_is_number_null_or_absent(self) -> None:
        self.assertEqual(
            encode(request(1, "host.info", {})),
            '{"jsonrpc":"2.0","id":1,"method":"host.info","params":{}}',
        )
        self.assertEqual(
            encode(notification("$/cancel", {"id": 3})),
            '{"jsonrpc":"2.0","method":"$/cancel","params":{"id":3}}',
        )
        self.assertEqual(
            encode(refusal(ProtocolError(PARSE_ERROR, "line 4 is not JSON"))),
            '{"jsonrpc":"2.0","id":null,"error":{"code":-32700,"message":"line 4 is not JSON",'
            '"data":{"slug":"parse_error"}}}',
        )

    def test_absent_and_null_id_decode_apart(self) -> None:
        absent = decode('{"jsonrpc":"2.0","method":"host.log","params":{}}')
        nulled = decode('{"jsonrpc":"2.0","id":null,"error":{"code":-32700,"message":"x"}}')

        self.assertFalse("id" in absent)
        self.assertTrue("id" in nulled)
        self.assertIsNone(nulled["id"])
        self.assertTrue(is_notification(absent))
        self.assertTrue(is_response(nulled))

    def test_three_shapes(self) -> None:
        self.assertTrue(is_request(request(1, "host.info", {})))
        self.assertTrue(is_notification(notification("host.log", {})))
        self.assertTrue(is_response(response(1, {})))
        self.assertTrue(is_response(failure(1, ProtocolError(PARSE_ERROR, "x"))))
        self.assertFalse(is_request(notification("host.log", {})))

    def test_envelope_is_closed(self) -> None:
        refused_for = refused('{"jsonrpc":"2.0","id":1,"method":"shutdown","params":{},"extra":1}')

        self.assertEqual(refused_for.code, INVALID_REQUEST)
        self.assertIn('"extra"', refused_for.message)

    def test_payload_is_open(self) -> None:
        line = '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"later":true}}'

        self.assertEqual(encode(decode(line)), line)

    def test_top_level_array(self) -> None:
        self.assertEqual(refused("[1,2]").code, INVALID_REQUEST)
        self.assertIn("batch requests are not supported", refused("[]").message)

    def test_not_json_versus_not_a_message(self) -> None:
        self.assertEqual(refused("not json").code, PARSE_ERROR)
        self.assertEqual(refused("").code, PARSE_ERROR)
        self.assertEqual(refused("3").code, INVALID_REQUEST)
        self.assertEqual(refused('"a string"').code, INVALID_REQUEST)
        self.assertEqual(refused("null").code, INVALID_REQUEST)

    def test_states_the_one_version(self) -> None:
        self.assertIn("states none", refused('{"id":1,"method":"shutdown","params":{}}').message)
        self.assertIn(
            'jsonrpc must be "2.0"',
            refused('{"jsonrpc":"1.0","id":1,"method":"shutdown","params":{}}').message,
        )

    def test_id_is_integer(self) -> None:
        self.assertIn(
            "integer",
            refused('{"jsonrpc":"2.0","id":"1","method":"shutdown","params":{}}').message,
        )
        self.assertIn(
            "integer",
            refused('{"jsonrpc":"2.0","id":1.5,"method":"shutdown","params":{}}').message,
        )
        self.assertIn(
            "integer",
            refused('{"jsonrpc":"2.0","id":true,"method":"shutdown","params":{}}').message,
        )

    def test_only_two_notifications(self) -> None:
        decode('{"jsonrpc":"2.0","method":"$/cancel","params":{"id":1}}')
        decode('{"jsonrpc":"2.0","method":"host.log","params":{}}')
        self.assertIn(
            "only $/cancel and host.log may be sent as a notification",
            refused('{"jsonrpc":"2.0","method":"shutdown","params":{}}').message,
        )

    def test_null_id_call_refused(self) -> None:
        self.assertIn(
            "only the one framing error carries",
            refused('{"jsonrpc":"2.0","id":null,"method":"shutdown","params":{}}').message,
        )

    def test_call_with_result_is_not_a_call(self) -> None:
        self.assertIn(
            "only a response does",
            refused('{"jsonrpc":"2.0","id":1,"method":"shutdown","result":{}}').message,
        )

    def test_response_shape(self) -> None:
        self.assertIn("no method and no id", refused('{"jsonrpc":"2.0","result":{}}').message)
        self.assertIn(
            "a result and an error",
            refused('{"jsonrpc":"2.0","id":1,"result":{},"error":{"code":-1,"message":"x"}}').message,
        )
        self.assertIn(
            "neither a result nor an error", refused('{"jsonrpc":"2.0","id":1}').message
        )
        self.assertIn(
            "may only carry an error",
            refused('{"jsonrpc":"2.0","id":null,"result":{}}').message,
        )

    def test_error_members_order(self) -> None:
        self.assertEqual(
            encode(
                failure(
                    3,
                    ProtocolError(
                        -32013,
                        "this migration declares that it cannot be undone",
                        {"reason": "gone"},
                    ),
                )
            ),
            '{"jsonrpc":"2.0","id":3,"error":{"code":-32013,"message":'
            '"this migration declares that it cannot be undone",'
            '"data":{"slug":"declared_irreversible","reason":"gone"}}}',
        )

    def test_method_is_a_string(self) -> None:
        self.assertIn(
            "method is a string",
            refused('{"jsonrpc":"2.0","id":1,"method":3,"params":{}}').message,
        )

    def test_encode_has_js_stringify_semantics(self) -> None:
        self.assertEqual(
            encode(request(1, "host.db.query", {"sql": "s", "args": [float("nan")]})),
            '{"jsonrpc":"2.0","id":1,"method":"host.db.query","params":{"sql":"s","args":[null]}}',
        )

        line = encode(request(1, "host.log", {"message": "\ud83d"}))

        self.assertIn("\\ud83d", line)
        line.encode("utf-8")

    def test_separators_reach_the_line_unescaped(self) -> None:
        query = f"SELECT id{LINE_SEPARATOR}FROM users{PARAGRAPH_SEPARATOR}WHERE active"
        line = encode(
            request(
                1,
                HOST_SCHEMA_APPLY,
                {"operations": [{"op": "create_view", "view": "active_users", "query": query}]},
            )
        )

        self.assertIn(query, line)
        self.assertNotIn("\\u202", line)


if __name__ == "__main__":
    unittest.main()
