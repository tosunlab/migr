"""The rules only a real process has, driven through `python -m migr`.

docs/protocol.md section 2.1 calls a corrupted stdout the commonest way a new SDK fails, and it fails as
a parse error three messages later rather than where the print happened -- so the guard is worth a spawned
child. Section 9 owes two more: end of file on stdin ends the process, and after answering shutdown it
exits 0. The project it is pointed at is a real one: migration files on disk, imported by path.
"""

import json
import os
import pathlib
import subprocess
import sys
import tempfile
import threading
import unittest

_SRC = str(pathlib.Path(__file__).resolve().parents[1] / "src")

MIGRATIONS = {
    "migrations/20260727T153000_add_users.py": (
        "import sys\n"
        "from migr.type import t\n"
        "\n"
        "def up(s):\n"
        '    print("a console line must not reach stdout")\n'
        '    sys.stdout.write("a direct write must not reach stdout\\n")\n'
        '    s.create_table("users").column("email", t.string(255)).apply()\n'
    ),
    "migrations/20260727T153100_add_teams.py": (
        "from migr.type import t\n"
        "\n"
        "dependencies = ['20260727T153000']\n"
        "\n"
        "def up(s):\n"
        '    s.create_table("teams").column("name", t.string(80)).apply()\n'
        "\n"
        "def down(s):\n"
        '    s.table("teams").apply()\n'
    ),
}


def handshake_for(dir: str) -> str:
    """handshake_for is the first line on the channel, which no other request may precede."""
    return (
        '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersions":[1],'
        '"irVersion":1,"client":{"name":"migr","version":"0.1.0"},"migrations":'
        f'{{"dir":{json.dumps(dir)},"language":"python"}},"database":'
        '{"name":"default","driver":"postgres"}}}'
    )


class Child:
    """Child is one spawned runtime, and the two streams a test reads it through."""

    def __init__(self, files: dict[str, str]) -> None:
        self._root = tempfile.TemporaryDirectory(prefix="migr-process-")
        self.root = self._root.name
        os.makedirs(os.path.join(self.root, "migrations"), exist_ok=True)

        for path, contents in files.items():
            full = os.path.join(self.root, path)
            os.makedirs(os.path.dirname(full), exist_ok=True)
            with open(full, "w", encoding="utf-8") as handle:
                handle.write(contents)

        env = dict(os.environ)
        env["PYTHONPATH"] = _SRC + os.pathsep + env.get("PYTHONPATH", "")

        self._proc = subprocess.Popen(
            [sys.executable, "-m", "migr"],
            cwd=self.root,
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            env=env,
        )
        self._stderr = bytearray()
        self._pump = threading.Thread(target=self._drain_stderr, daemon=True)
        self._pump.start()

    def _drain_stderr(self) -> None:
        for chunk in iter(lambda: self._proc.stderr.read(4096), b""):
            self._stderr.extend(chunk)

    def handshake(self) -> str:
        return handshake_for(os.path.join(self.root, "migrations"))

    def send(self, line: str) -> None:
        assert self._proc.stdin is not None
        self._proc.stdin.write((line + "\n").encode("utf-8"))
        self._proc.stdin.flush()

    def take(self, timeout: float = 10.0) -> str:
        box: dict = {}

        def read() -> None:
            box["line"] = self._proc.stdout.readline()

        reader = threading.Thread(target=read, daemon=True)
        reader.start()
        reader.join(timeout)

        if reader.is_alive():
            raise AssertionError("waited for a line on stdout")

        return box["line"].decode("utf-8").rstrip("\n")

    def close(self) -> None:
        assert self._proc.stdin is not None
        self._proc.stdin.close()

    def logged(self) -> str:
        return bytes(self._stderr).decode("utf-8", "replace")

    def done(self, timeout: float = 10.0) -> int:
        code = self._proc.wait(timeout=timeout)
        self._pump.join(timeout=2.0)
        return code

    def remove(self) -> None:
        self._proc.kill()
        self._proc.wait()
        for stream in (self._proc.stdin, self._proc.stdout, self._proc.stderr):
            try:
                if stream is not None:
                    stream.close()
            except OSError:
                pass
        self._root.cleanup()


def opened(child: Child) -> str:
    child.send(child.handshake())
    return child.take()


class ProcessTest(unittest.TestCase):
    def test_handshake_and_shutdown(self) -> None:
        child = Child(MIGRATIONS)
        try:
            self.assertRegex(opened(child), r'^\{"jsonrpc":"2\.0","id":1,"result":\{"protocolVersion":1,')

            child.send('{"jsonrpc":"2.0","id":2,"method":"shutdown","params":{}}')
            self.assertEqual(child.take(), '{"jsonrpc":"2.0","id":2,"result":{}}')
            self.assertEqual(child.done(), 0)
        finally:
            child.remove()

    def test_discover(self) -> None:
        child = Child(MIGRATIONS)
        try:
            opened(child)
            child.send('{"jsonrpc":"2.0","id":2,"method":"migration.discover","params":{}}')

            self.assertEqual(
                child.take(),
                '{"jsonrpc":"2.0","id":2,"result":{"migrations":['
                '{"version":"20260727T153000","file":"20260727T153000_add_users.py","dependencies":[]},'
                '{"version":"20260727T153100","file":"20260727T153100_add_teams.py",'
                '"dependencies":["20260727T153000"]}]}}',
            )
        finally:
            child.remove()

    def test_execute(self) -> None:
        child = Child(MIGRATIONS)
        try:
            opened(child)
            child.send(
                '{"jsonrpc":"2.0","id":2,"method":"migration.execute","params":'
                '{"id":"20260727T153000","direction":"up","mode":"apply"}}'
            )
            self.assertEqual(
                child.take(),
                '{"jsonrpc":"2.0","id":1,"method":"host.schema.apply","params":{"operations":'
                '[{"op":"create_table","table":"users","columns":'
                '[{"name":"email","type":"string(255)","nullable":false}]}]}}',
            )

            child.send('{"jsonrpc":"2.0","id":1,"result":{"recorded":1}}')
            self.assertEqual(child.take(), '{"jsonrpc":"2.0","id":2,"result":{"operations":1}}')
        finally:
            child.remove()

    def test_no_down_refused(self) -> None:
        child = Child(MIGRATIONS)
        try:
            opened(child)
            child.send(
                '{"jsonrpc":"2.0","id":2,"method":"migration.execute","params":'
                '{"id":"20260727T153000","direction":"down","mode":"apply"}}'
            )
            self.assertEqual(
                child.take(),
                '{"jsonrpc":"2.0","id":2,"error":{"code":-32012,"message":'
                '"20260727T153000_add_users.py authors no down of its own",'
                '"data":{"slug":"no_down_authored"}}}',
            )
        finally:
            child.remove()

    def test_prints_go_to_stderr(self) -> None:
        child = Child(MIGRATIONS)
        try:
            opened(child)
            child.send(
                '{"jsonrpc":"2.0","id":2,"method":"migration.execute","params":'
                '{"id":"20260727T153000","direction":"up","mode":"apply"}}'
            )
            self.assertRegex(child.take(), r'^\{"jsonrpc":"2\.0","id":1,"method":"host\.schema\.apply"')

            child.send('{"jsonrpc":"2.0","id":1,"result":{"recorded":1}}')
            self.assertEqual(child.take(), '{"jsonrpc":"2.0","id":2,"result":{"operations":1}}')

            child.close()
            self.assertEqual(child.done(), 0)
            self.assertRegex(child.logged(), "a console line must not reach stdout")
            self.assertRegex(child.logged(), "a direct write must not reach stdout")
        finally:
            child.remove()

    def test_unloadable_directory_reported_at_discover(self) -> None:
        child = Child({"migrations/README.md": "these are the migrations\n"})
        try:
            opened(child)
            child.send('{"jsonrpc":"2.0","id":2,"method":"migration.discover","params":{}}')
            answered = child.take()

            self.assertRegex(answered, '"code":-32603')
            self.assertRegex(answered, r"README\.md is not")
        finally:
            child.remove()

    def test_missing_directory_reported_at_discover(self) -> None:
        child = Child(MIGRATIONS)
        try:
            child.send(handshake_for(os.path.join(child.root, "not-the-migrations-directory")))
            child.take()

            child.send('{"jsonrpc":"2.0","id":2,"method":"migration.discover","params":{}}')
            answered = child.take()

            self.assertRegex(answered, '"code":-32603')
            self.assertRegex(answered, r"not-the-migrations-directory could not be read")
        finally:
            child.remove()

    def test_eof_ends(self) -> None:
        child = Child(MIGRATIONS)
        try:
            child.close()
            self.assertEqual(child.done(), 0)
        finally:
            child.remove()

    def test_malformed_line(self) -> None:
        child = Child(MIGRATIONS)
        try:
            child.send("not json")
            self.assertRegex(child.take(), r'^\{"jsonrpc":"2\.0","id":null,"error":\{"code":-32700,')
            self.assertEqual(child.done(), 1)
        finally:
            child.remove()

    def _answered_execute(self, body: str) -> dict:
        child = Child({"migrations/20260727T153000_boom.py": body})
        try:
            opened(child)
            child.send(
                '{"jsonrpc":"2.0","id":3,"method":"migration.execute","params":'
                '{"id":"20260727T153000","direction":"up","mode":"apply"}}'
            )
            return json.loads(child.take())
        finally:
            child.remove()

    def test_sys_exit_in_up_is_answered(self) -> None:
        answer = self._answered_execute("import sys\n\ndef up(s):\n    sys.exit(3)\n")

        self.assertEqual(answer["id"], 3)
        self.assertEqual(answer["error"]["data"]["slug"], "migration_failed")

    def test_keyboard_interrupt_in_up_is_answered(self) -> None:
        answer = self._answered_execute("def up(s):\n    raise KeyboardInterrupt()\n")

        self.assertEqual(answer["id"], 3)
        self.assertEqual(answer["error"]["data"]["slug"], "migration_failed")

    def test_child_output_stays_off_stdout(self) -> None:
        body = (
            "import os\nimport subprocess\nimport sys\nfrom migr import t\n\n"
            "def up(s):\n"
            "    subprocess.run([sys.executable, '-c', \"print('child-subprocess')\"])\n"
            "    os.system('echo child-ossystem')\n"
            '    s.create_table("x").column("id", t.int64()).apply()\n'
        )
        child = Child({"migrations/20260727T153000_child.py": body})
        try:
            opened(child)
            child.send(
                '{"jsonrpc":"2.0","id":3,"method":"migration.execute","params":'
                '{"id":"20260727T153000","direction":"up","mode":"apply"}}'
            )

            apply = child.take()
            self.assertRegex(apply, r'"method":"host\.schema\.apply"')
            self.assertNotIn("child-", apply)

            child.send('{"jsonrpc":"2.0","id":1,"result":{"recorded":1}}')
            final = child.take()
            self.assertRegex(final, r'"result":\{"operations":1\}')

            child.close()
            child.done()

            self.assertIn("child-subprocess", child.logged())
            self.assertIn("child-ossystem", child.logged())
        finally:
            child.remove()

    def test_eof_ends_process_while_user_code_runs(self) -> None:
        body = "import time\n\ndef up(s):\n    time.sleep(30)\n"
        child = Child({"migrations/20260727T153000_slow.py": body})
        try:
            opened(child)
            child.send(
                '{"jsonrpc":"2.0","id":3,"method":"migration.execute","params":'
                '{"id":"20260727T153000","direction":"up","mode":"apply"}}'
            )
            child.close()

            self.assertEqual(child.done(timeout=15), 0)
        finally:
            child.remove()


if __name__ == "__main__":
    unittest.main()
