"""Every runtime conformance fixture, expressed in Python, emits the bytes its manifest requires.

Each Python source is loaded the way the loader loads one, run against a recording sink, and the
operations it emits in each direction are compared with the fixture JSON byte for byte.
"""

from __future__ import annotations

import importlib.util
import json
import os
import unittest

from migr.operation import encode

from .support import RecordingSchema, canonical

FIXTURES = os.path.join(support_dir := os.path.dirname(os.path.abspath(__file__)), "..", "..", "..")
FIXTURES = os.path.normpath(FIXTURES)
SOURCES = os.path.join(FIXTURES, "test", "conformance", "runtime", "testdata", "sources", "python")
MANIFESTS = os.path.join(FIXTURES, "test", "conformance", "runtime", "testdata", "fixtures")
DECLARED = os.path.join(FIXTURES, "test", "conformance", "runtime", "testdata", "declared", "python")


def _load(path: str):
    """_load imports one source module under a private name, never by adding its directory to sys.path."""
    name = f"_migr_fixture_{os.path.basename(path).removesuffix('.py')}"
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def _facts(module) -> dict:
    """_facts reads the migration a module declares, from a `migration` object or named attributes."""
    if hasattr(module, "migration"):
        m = module.migration
        return {
            "up": m.up,
            "down": m.down,
            "irreversible": m.irreversible,
            "phase": m.phase,
            "dependencies": m.dependencies,
            "online": m.online,
            "replaces": m.replaces,
        }
    return {
        "up": getattr(module, "up", None),
        "down": getattr(module, "down", None),
        "irreversible": getattr(module, "irreversible", None),
        "phase": getattr(module, "phase", None),
        "dependencies": getattr(module, "dependencies", None),
        "online": getattr(module, "online", None),
        "replaces": getattr(module, "replaces", None),
    }


def _run(fn, fixture: dict, direction: str) -> list[str]:
    """_run runs one direction against a recording sink and returns the bytes it emitted."""
    schema = RecordingSchema(
        reads=fixture.get("reads"),
        writes=fixture.get("writes"),
        direction=direction,
    )
    fn(schema)
    return [encode(op) for op in schema.emitted]


def _phase_document(phase) -> dict:
    """_phase_document renders a declared phase as the fixture states one."""
    document = {"change": phase.change, "name": phase.name}
    if phase.after is not None:
        document["after"] = phase.after
    return document


class FixturesTest(unittest.TestCase):
    pass


def _make(stem: str, source: str, manifest: str):
    def test(self: FixturesTest) -> None:
        with open(manifest, encoding="utf-8") as handle:
            fixture = json.load(handle)

        facts = _facts(_load(source))

        self.assertIsNotNone(facts["up"], f"{stem} authors no up")
        self.assertEqual(_run(facts["up"], fixture, "up"), [canonical(op) for op in fixture["up"]])

        if "down" in fixture:
            self.assertIsNotNone(facts["down"], f"{stem} should author a down")
            self.assertEqual(
                _run(facts["down"], fixture, "down"),
                [canonical(op) for op in fixture["down"]],
            )
        else:
            refusal = fixture["downRefusal"]
            self.assertIsNone(facts["down"], f"{stem} authors a down the fixture refuses")
            if refusal["code"] == "declared_irreversible":
                self.assertEqual(facts["irreversible"], refusal["reason"])
            else:
                self.assertIsNone(facts["irreversible"])

        if "phase" in fixture:
            self.assertEqual(_phase_document(facts["phase"]), fixture["phase"])
        if "dependencies" in fixture:
            self.assertEqual(facts["dependencies"], fixture["dependencies"])
        if "replaces" in fixture:
            self.assertEqual(facts["replaces"], fixture["replaces"])
        if "online" in fixture:
            self.assertEqual(facts["online"], fixture["online"])

    test.__name__ = f"test_{stem}"
    return test


def _register() -> None:
    stems = sorted(f.removesuffix(".py") for f in os.listdir(SOURCES) if f.endswith(".py"))
    for stem in stems:
        source = os.path.join(SOURCES, f"{stem}.py")
        manifest = os.path.join(MANIFESTS, f"{stem}.json")
        setattr(FixturesTest, f"test_{stem}", _make(stem, source, manifest))


_register()


class DeclaredFixturesTest(unittest.TestCase):
    def test_declared_sources_emit_through_the_schema(self) -> None:
        names = sorted(f for f in os.listdir(DECLARED) if f.endswith(".py"))
        self.assertTrue(names, "no declared Python fixtures to check")
        for name in names:
            with self.subTest(name=name):
                module = _load(os.path.join(DECLARED, name))
                self.assertTrue(hasattr(module, "declare"), f"{name} defines no declare")
                schema = RecordingSchema()
                module.declare(schema)
                self.assertTrue(schema.emitted, f"{name} emitted nothing")


if __name__ == "__main__":
    unittest.main()
