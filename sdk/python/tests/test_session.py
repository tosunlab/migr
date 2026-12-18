"""The session over a pair of streams, which is everything about it except the process.

One read loop is what keeps $/cancel readable while work runs on a worker thread, and the two tables are
what keep an id unique within its own direction. Both are asserted here rather than reasoned about.
"""

import io
import queue
import threading
import unittest
from unittest import mock

from migr.column import literal
from migr.load import Registry
from migr.migration import Migration
from migr.operation import DataBackfill, Raw
from migr.session import EXIT_FAILED, EXIT_OK, run
from migr.type import t
from migr.wire.message import decode, encode, notification, request, response

FILE = "20260727T153000_add_users.py"
VERSION = "20260727T153000"

HANDSHAKE = {
    "protocolVersions": [1],
    "irVersion": 1,
    "client": {"name": "migr", "version": "0.1.0"},
    "migrations": {"dir": "/srv/app/migrations", "language": "python"},
    "database": {"name": "default", "driver": "postgres"},
}


def _creating_up(s):
    s.create_table("users").column("id", t.uuid()).primary_key("id").apply()


CREATING = Migration(up=_creating_up)


class _Source:
    """_Source is a blocking byte stream the test feeds the session's reader one chunk at a time."""

    def __init__(self) -> None:
        self._q: queue.Queue = queue.Queue()

    def __iter__(self):
        return self

    def __next__(self) -> bytes:
        item = self._q.get()

        if item is None:
            raise StopIteration

        return item

    def push(self, chunk: bytes) -> None:
        self._q.put(chunk)

    def close(self) -> None:
        self._q.put(None)


class Session:
    """Session is one running session, and the two ends a test drives it from."""

    def __init__(self, loaded) -> None:
        self._source = _Source()
        self._out: queue.Queue = queue.Queue()
        self._code: dict = {}

        def load(project):
            registry = Registry()
            for file, namespace in loaded:
                registry.add(file, namespace)
            return registry

        def send(line: str) -> None:
            self._out.put(line)

        def target() -> None:
            self._code["code"] = run(load=load, input=self._source, send=send)

        self._thread = threading.Thread(target=target, daemon=True)
        self._thread.start()

    def send(self, m) -> None:
        self._source.push((encode(m) + "\n").encode("utf-8"))

    def send_raw(self, text: str) -> None:
        self._source.push((text + "\n").encode("utf-8"))

    def take(self, timeout: float = 5.0):
        return decode(self._out.get(timeout=timeout))

    def take_raw(self, timeout: float = 5.0) -> str:
        return self._out.get(timeout=timeout)

    def close(self) -> None:
        self._source.close()

    def done(self, timeout: float = 5.0) -> int:
        self._thread.join(timeout)
        return self._code.get("code")


def opened(*loaded) -> Session:
    return Session(loaded)


def handshaken(*loaded) -> Session:
    session = opened(*loaded)
    session.send(request(1, "initialize", HANDSHAKE))
    answer = session.take()
    assert answer.get("error") is None, f"the handshake failed: {answer.get('error')}"
    return session


def ended(session: Session) -> int:
    session.send(request(99, "shutdown", {}))
    session.take()
    return session.done()


def failure_of(answer) -> dict:
    assert answer.get("error") is not None, f"the answer carries no error: {answer}"
    data = answer["error"]["data"]
    return {
        "code": answer["error"]["code"],
        "slug": str(data["slug"]),
        "message": answer["error"]["message"],
        "data": data,
    }


def whole(**over) -> dict:
    """whole builds a module namespace holding one whole-migration object with the given overrides."""
    fields = {"up": _creating_up}
    fields.update(over)
    return {"migration": Migration(**fields)}


class SessionTest(unittest.TestCase):
    def setUp(self) -> None:
        self.stderr = io.StringIO()
        patched = mock.patch("sys.stderr", self.stderr)
        patched.start()
        self.addCleanup(patched.stop)

    def test_handshake(self) -> None:
        session = opened()
        session.send(request(1, "initialize", HANDSHAKE))
        answer = session.take()
        result = answer["result"]

        self.assertEqual(answer["id"], 1)
        self.assertEqual(result["protocolVersion"], 1)
        self.assertEqual(result["runtime"]["name"], "python")
        self.assertEqual(result["sdk"]["name"], "migr")
        self.assertEqual(ended(session), EXIT_OK)

    def test_protocol_version_refused(self) -> None:
        session = opened()
        session.send(request(1, "initialize", {**HANDSHAKE, "protocolVersions": [2, 3]}))
        refused = failure_of(session.take())

        self.assertEqual(refused["code"], -32001)
        self.assertEqual(refused["slug"], "unsupported_protocol")
        self.assertEqual(refused["data"]["supported"], [1])

        session.close()
        self.assertEqual(session.done(), EXIT_OK)

    def test_any_ir_accepted_zero_refused(self) -> None:
        for stated in [1, 2, 3]:
            session = opened()
            session.send(request(1, "initialize", {**HANDSHAKE, "irVersion": stated}))
            answer = session.take()

            self.assertIsNone(answer.get("error"), f"stating irVersion {stated} was refused")
            self.assertEqual(ended(session), EXIT_OK)

        session = opened()
        session.send(request(1, "initialize", {**HANDSHAKE, "irVersion": 0}))
        self.assertEqual(failure_of(session.take())["slug"], "unsupported_ir")

        session.close()
        session.done()

    def test_data_op_against_v1_refused(self) -> None:
        def up(s):
            s.apply(DataBackfill(table="users", column="plan", type=t.string(16), value=literal("free")))

        session = handshaken([FILE, {"migration": Migration(up=up)}])
        session.send(request(2, "migration.execute", {"id": VERSION, "direction": "up", "mode": "apply"}))
        answer = session.take()

        self.assertIsNone(answer.get("method"), "the operation reached the host before refusal")
        refused = failure_of(answer)
        self.assertEqual(refused["slug"], "unsupported_ir")
        for want in ["data_backfill", "irVersion 2", "stated 1"]:
            self.assertIn(want, refused["message"])

        self.assertEqual(ended(session), EXIT_OK)

    def test_before_initialize_and_second_initialize(self) -> None:
        session = opened()
        session.send(request(1, "migration.discover", {}))
        self.assertEqual(failure_of(session.take())["slug"], "session_state")

        session.send(request(2, "initialize", HANDSHAKE))
        session.take()

        session.send(request(3, "initialize", HANDSHAKE))
        self.assertEqual(failure_of(session.take())["slug"], "session_state")

        self.assertEqual(ended(session), EXIT_OK)

    def test_unknown_method(self) -> None:
        session = handshaken()
        session.send(request(2, "migration.rewind", {}))
        refused = failure_of(session.take())

        self.assertEqual(refused["code"], -32601)
        self.assertEqual(refused["slug"], "method_not_found")
        self.assertEqual(ended(session), EXIT_OK)

    def test_discover_dependencies(self) -> None:
        session = handshaken([FILE, whole(dependencies=["20260726T090000"])])
        session.send(request(2, "migration.discover", {}))
        result = session.take()["result"]

        self.assertEqual(
            result["migrations"],
            [{"version": VERSION, "file": FILE, "dependencies": ["20260726T090000"]}],
        )
        self.assertEqual(ended(session), EXIT_OK)

    def test_discover_phase_with_after(self) -> None:
        from migr.migration import Phase

        session = handshaken([FILE, whole(phase=Phase(change="users.email", name="contract", after="swap"))])
        session.send(request(2, "migration.discover", {}))
        result = session.take()["result"]

        self.assertEqual(
            result["migrations"],
            [
                {
                    "version": VERSION,
                    "file": FILE,
                    "dependencies": [],
                    "phase": {"change": "users.email", "name": "contract", "after": "swap"},
                }
            ],
        )
        self.assertEqual(ended(session), EXIT_OK)

    def test_discover_phase_without_after(self) -> None:
        from migr.migration import Phase

        session = handshaken([FILE, whole(phase=Phase(change="users.email", name="expand"))])
        session.send(request(2, "migration.discover", {}))
        result = session.take()["result"]

        self.assertEqual(result["migrations"][0]["phase"], {"change": "users.email", "name": "expand"})
        self.assertEqual(ended(session), EXIT_OK)

    def test_discover_online(self) -> None:
        session = handshaken([FILE, whole(online="shadow_table")])
        session.send(request(2, "migration.discover", {}))
        result = session.take()["result"]

        self.assertEqual(
            result["migrations"],
            [{"version": VERSION, "file": FILE, "dependencies": [], "online": "shadow_table"}],
        )
        self.assertEqual(ended(session), EXIT_OK)

    def test_discover_replaces(self) -> None:
        session = handshaken([FILE, whole(replaces=["20260101T000000", "20260102T000000"])])
        session.send(request(2, "migration.discover", {}))
        result = session.take()["result"]

        self.assertEqual(
            result["migrations"],
            [
                {
                    "version": VERSION,
                    "file": FILE,
                    "dependencies": [],
                    "replaces": ["20260101T000000", "20260102T000000"],
                }
            ],
        )
        self.assertEqual(ended(session), EXIT_OK)

    def test_execute_emits(self) -> None:
        session = handshaken([FILE, {"migration": CREATING}])
        session.send(request(2, "migration.execute", {"id": VERSION, "direction": "up", "mode": "apply"}))
        callback = session.take()

        self.assertEqual(callback["method"], "host.schema.apply")
        self.assertEqual(callback["id"], 1)
        self.assertEqual(len(callback["params"]["operations"]), 1)

        session.send(response(1, {"recorded": 1}))
        answer = session.take()

        self.assertEqual(answer["result"], {"operations": 1})
        self.assertEqual(answer["id"], 2)
        self.assertEqual(ended(session), EXIT_OK)

    def test_query_returns_text(self) -> None:
        seen: list = []

        def up(s):
            rows = s.query("SELECT count(*) AS n FROM users WHERE email IS $1", "NULL")
            seen.extend(rows.rows)
            s.apply(Raw(driver="postgres", sql="ANALYZE users"))

        session = handshaken([FILE, {"migration": Migration(up=up)}])
        session.send(request(2, "migration.execute", {"id": VERSION, "direction": "up", "mode": "apply"}))

        read = session.take()
        self.assertEqual(read["method"], "host.db.query")
        self.assertEqual(
            read["params"], {"sql": "SELECT count(*) AS n FROM users WHERE email IS $1", "args": ["NULL"]}
        )

        session.send(response(1, {"columns": ["n"], "rows": [["4711"], [None]]}))

        self.assertEqual(session.take()["method"], "host.schema.apply")
        session.send(response(2, {"recorded": 1}))

        self.assertEqual(session.take()["result"], {"operations": 1})
        self.assertEqual(seen, [["4711"], [None]])
        self.assertEqual(ended(session), EXIT_OK)

    def test_sequential_callbacks(self) -> None:
        answers: list = []

        def up(s):
            one = s.info()
            two = s.exec("ANALYZE users")
            answers.extend([one.driver, two.rows_affected])
            s.apply(Raw(driver="postgres", sql="SELECT 1"))

        session = handshaken([FILE, {"migration": Migration(up=up)}])
        session.send(request(2, "migration.execute", {"id": VERSION, "direction": "up", "mode": "apply"}))

        first = session.take()
        self.assertEqual(first["method"], "host.info")
        session.send(
            response(
                1,
                {
                    "database": "default",
                    "driver": "postgres",
                    "server": "17.2",
                    "transactionalDDL": True,
                    "mode": "apply",
                },
            )
        )

        second = session.take()
        self.assertEqual(second["method"], "host.db.exec")
        session.send(response(2, {"rowsAffected": "7", "executed": True}))

        self.assertEqual(session.take()["method"], "host.schema.apply")
        session.send(response(3, {"recorded": 1}))
        session.take()

        self.assertEqual(answers, ["postgres", "7"])
        self.assertEqual(ended(session), EXIT_OK)

    def test_error_reaches_migration_as_slug(self) -> None:
        slug: list = []

        def up(s):
            try:
                s.query("DELETE FROM users")
            except Exception as thrown:
                slug.append(getattr(thrown, "slug", ""))
            s.apply(Raw(driver="postgres", sql="SELECT 1"))

        session = handshaken([FILE, {"migration": Migration(up=up)}])
        session.send(request(2, "migration.execute", {"id": VERSION, "direction": "up", "mode": "apply"}))
        session.take()

        session.send(
            {
                "jsonrpc": "2.0",
                "id": 1,
                "error": {"code": -32020, "message": "that statement could write", "data": {"slug": "not_read_only"}},
            }
        )

        self.assertEqual(session.take()["method"], "host.schema.apply")
        session.send(response(2, {"recorded": 1}))
        session.take()

        self.assertEqual(slug, ["not_read_only"])
        self.assertEqual(ended(session), EXIT_OK)

    def test_cancel_stops_at_next_call(self) -> None:
        reached: list = []

        def up(s):
            s.info()
            reached.append(True)
            s.apply(Raw(driver="postgres", sql="SELECT 1"))

        session = handshaken([FILE, {"migration": Migration(up=up)}])
        session.send(request(2, "migration.execute", {"id": VERSION, "direction": "up", "mode": "apply"}))
        session.take()

        session.send(notification("$/cancel", {"id": 2}))
        answer = failure_of(session.take())

        self.assertEqual(answer["code"], -32030)
        self.assertEqual(answer["slug"], "canceled")
        self.assertEqual(reached, [])
        self.assertEqual(ended(session), EXIT_OK)

    def test_finishes_after_cancel_still_canceled(self) -> None:
        def up(s):
            s.apply(Raw(driver="postgres", sql="SELECT 1"))
            s.signal.wait()

        session = handshaken([FILE, {"migration": Migration(up=up)}])
        session.send(request(2, "migration.execute", {"id": VERSION, "direction": "up", "mode": "apply"}))

        emitting = session.take()
        session.send(response(emitting["id"], {"recorded": 1}))
        session.send(notification("$/cancel", {"id": 2}))

        answer = failure_of(session.take())
        self.assertEqual(answer["slug"], "canceled")
        self.assertEqual(ended(session), EXIT_OK)

    def test_host_records_fewer(self) -> None:
        session = handshaken([FILE, {"migration": CREATING}])
        session.send(request(2, "migration.execute", {"id": VERSION, "direction": "up", "mode": "apply"}))
        emitting = session.take()

        session.send(response(emitting["id"], {"recorded": 0}))
        answer = failure_of(session.take())

        self.assertEqual(answer["slug"], "migration_failed")
        self.assertRegex(answer["message"], "recorded 0 of the 1 operations sent")
        self.assertEqual(ended(session), EXIT_OK)

    def test_cancel_nothing_running_ignored(self) -> None:
        session = handshaken([FILE, {"migration": CREATING}])
        session.send(notification("$/cancel", {"id": 77}))
        session.send(request(2, "migration.discover", {}))

        self.assertEqual(session.take()["id"], 2)
        self.assertEqual(ended(session), EXIT_OK)

    def test_unknown_migration_id(self) -> None:
        session = handshaken([FILE, {"migration": CREATING}])
        session.send(
            request(2, "migration.execute", {"id": "20990101T000000", "direction": "up", "mode": "apply"})
        )

        self.assertEqual(failure_of(session.take())["slug"], "unknown_migration")
        self.assertEqual(ended(session), EXIT_OK)

    def test_no_down_authored(self) -> None:
        session = handshaken([FILE, {"migration": CREATING}])
        session.send(request(2, "migration.execute", {"id": VERSION, "direction": "down", "mode": "apply"}))
        refused = failure_of(session.take())

        self.assertEqual(refused["code"], -32012)
        self.assertEqual(refused["slug"], "no_down_authored")
        self.assertRegex(refused["message"], FILE)
        self.assertEqual(ended(session), EXIT_OK)

    def test_declared_irreversible(self) -> None:
        session = handshaken([FILE, {"migration": Migration(up=_creating_up, irreversible="the rows are gone")}])
        session.send(request(2, "migration.execute", {"id": VERSION, "direction": "down", "mode": "apply"}))
        refused = failure_of(session.take())

        self.assertEqual(refused["code"], -32013)
        self.assertEqual(refused["data"]["reason"], "the rows are gone")
        self.assertEqual(ended(session), EXIT_OK)

    def test_migration_own_failure(self) -> None:
        def up(s):
            raise RuntimeError("the accounts table is not there")

        session = handshaken([FILE, {"migration": Migration(up=up)}])
        session.send(request(2, "migration.execute", {"id": VERSION, "direction": "up", "mode": "apply"}))
        refused = failure_of(session.take())

        self.assertEqual(refused["slug"], "migration_failed")
        self.assertRegex(refused["message"], "accounts table is not there")
        self.assertEqual(ended(session), EXIT_OK)
        self.assertIn("Traceback", self.stderr.getvalue())
        self.assertIn("in up", self.stderr.getvalue())

    def test_validation(self) -> None:
        def bad_validate():
            raise RuntimeError("this migration needs a column it has not got")

        session = handshaken(
            [FILE, {"migration": Migration(up=_creating_up, validate=bad_validate)}],
            ["20260728T090000_add_teams.py", {"migration": CREATING}],
        )
        session.send(request(2, "migration.validate", {"id": VERSION}))
        refused = failure_of(session.take())

        self.assertEqual(refused["slug"], "migration_failed")
        self.assertRegex(refused["message"], "needs a column")
        self.assertRegex(refused["message"], FILE)

        session.send(request(3, "migration.validate", {"id": "20260728T090000"}))
        self.assertEqual(session.take()["result"], {})
        self.assertEqual(ended(session), EXIT_OK)

    def test_invalid_params(self) -> None:
        session = handshaken([FILE, {"migration": CREATING}])
        session.send(request(2, "migration.execute", {"id": VERSION, "direction": "sideways", "mode": "apply"}))
        self.assertEqual(failure_of(session.take())["slug"], "invalid_params")

        session.send(request(3, "migration.validate", {}))
        self.assertEqual(failure_of(session.take())["slug"], "invalid_params")

        session.send(request(4, "migration.validate", {"id": ""}))
        self.assertEqual(failure_of(session.take())["slug"], "invalid_params")

        self.assertEqual(ended(session), EXIT_OK)

    def test_stray_response_dropped(self) -> None:
        session = handshaken([FILE, {"migration": CREATING}])
        session.send(response(4711, {"recorded": 0}))
        session.send(request(2, "migration.discover", {}))

        self.assertEqual(session.take()["id"], 2)
        self.assertEqual(ended(session), EXIT_OK)

    def test_eof_ends(self) -> None:
        session = handshaken([FILE, {"migration": CREATING}])
        session.close()
        self.assertEqual(session.done(), EXIT_OK)

    def test_malformed_line(self) -> None:
        session = opened()
        session.send_raw("not json")

        line = session.take_raw()
        self.assertRegex(line, r'^\{"jsonrpc":"2\.0","id":null,"error":\{"code":-32700,')
        self.assertEqual(session.done(), EXIT_FAILED)

    def test_failure_message_names_the_type(self) -> None:
        def up(s):
            assert 1 == 2

        session = handshaken([FILE, {"migration": Migration(up=up)}])
        session.send(request(2, "migration.execute", {"id": VERSION, "direction": "up", "mode": "apply"}))
        refused = failure_of(session.take())

        self.assertEqual(refused["slug"], "migration_failed")
        self.assertIn("AssertionError", refused["message"])
        self.assertEqual(ended(session), EXIT_OK)

    def test_failure_message_keeps_value(self) -> None:
        def up(s):
            {}["users"]

        session = handshaken([FILE, {"migration": Migration(up=up)}])
        session.send(request(2, "migration.execute", {"id": VERSION, "direction": "up", "mode": "apply"}))
        refused = failure_of(session.take())

        self.assertIn("KeyError", refused["message"])
        self.assertIn("'users'", refused["message"])
        self.assertEqual(ended(session), EXIT_OK)

    def test_log_notification(self) -> None:
        def up(s):
            s.log("info", "backfilling in chunks", {"chunk": "5000"})
            s.apply(Raw(driver="postgres", sql="SELECT 1"))

        session = handshaken([FILE, {"migration": Migration(up=up)}])
        session.send(request(2, "migration.execute", {"id": VERSION, "direction": "up", "mode": "apply"}))

        logged = session.take()
        self.assertNotIn("id", logged)
        self.assertEqual(
            logged["params"], {"level": "info", "message": "backfilling in chunks", "fields": {"chunk": "5000"}}
        )

        self.assertEqual(session.take()["method"], "host.schema.apply")
        session.send(response(1, {"recorded": 1}))
        session.take()
        self.assertEqual(ended(session), EXIT_OK)


if __name__ == "__main__":
    unittest.main()
