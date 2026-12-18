"""Every migration code sample in the README runs through the SDK.

Each fenced Python block that defines a migration (an `up`, a `declare`, or a `migration`) is run
against a recording sink, and each block that captures one itself is executed as written, so a sample
that drifts from the API fails here rather than in a reader's editor.
"""

from __future__ import annotations

import os
import unittest

from migr.migration import Migration
from migr.operation import encode
from migr.testing.capture import capture

from .support import RecordingSchema

README = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "README.md")


def _blocks() -> list[str]:
    """_blocks returns every fenced python code block in the README, in order."""
    with open(README, encoding="utf-8") as handle:
        text = handle.read()
    blocks: list[str] = []
    inside = False
    collected: list[str] = []
    for line in text.splitlines():
        if line.strip() == "```python":
            inside, collected = True, []
            continue
        if inside and line.strip() == "```":
            blocks.append("\n".join(collected))
            inside = False
            continue
        if inside:
            collected.append(line)
    return blocks


def _defines(block: str, name: str) -> bool:
    """_defines reports a block that defines one module-level name the loader reads."""
    return any(
        stripped.startswith(f"def {name}(") or stripped.startswith(f"{name} = ")
        for stripped in (line.lstrip() for line in block.splitlines())
    )


def _captures(block: str) -> bool:
    """_captures reports a block that runs a capture or reversal itself, staging its own answers."""
    return "capture(" in block or "reversal(" in block


def _run_migration(namespace: dict) -> None:
    """_run_migration runs whatever migration a block defined against a recording sink."""
    schema = RecordingSchema()
    if "migration" in namespace:
        namespace["migration"].up(schema)
    elif "up" in namespace:
        namespace["up"](schema)
    elif "declare" in namespace:
        namespace["declare"](schema)
    for op in schema.emitted:
        encode(op)


class ReadmeTest(unittest.TestCase):
    def test_the_readme_has_runnable_migration_samples(self) -> None:
        samples = [
            b for b in _blocks() if _captures(b) or any(_defines(b, n) for n in ("up", "declare", "migration"))
        ]
        self.assertGreaterEqual(len(samples), 6, "the README lost its migration samples")

    def test_every_migration_sample_runs_through_the_sdk(self) -> None:
        for block in _blocks():
            runnable_migration = any(
                _defines(block, name) for name in ("up", "declare", "migration")
            )
            if _captures(block):
                with self.subTest(block=block[:40]):
                    exec(compile(block, "<readme>", "exec"), {})
            elif runnable_migration:
                with self.subTest(block=block[:40]):
                    namespace: dict = {}
                    exec(compile(block, "<readme>", "exec"), namespace)
                    _run_migration(namespace)

    def test_a_captured_sample_matches_the_sdk_encoder(self) -> None:
        from migr.type import t

        add_users = Migration(
            up=lambda s: s.create_table("users").column("id", t.uuid()).primary_key("id").apply()
        )
        self.assertEqual(capture(add_users).kinds(), ["create_table"])


if __name__ == "__main__":
    unittest.main()
