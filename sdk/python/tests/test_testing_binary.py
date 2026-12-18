"""The ladder that finds migr, and why a missing one is a failure rather than a skip."""

import os
import stat
import tempfile
import unittest

from migr.testing import BINARY_VAR, NoBinaryError, ambient, found
from migr.testing.binary import Environment


def executable(name: str) -> str:
    """executable writes something this ladder will accept as a binary, and returns its path."""
    directory = tempfile.mkdtemp(prefix="migr-ladder-")
    path = os.path.join(directory, name)

    with open(path, "w", encoding="utf-8") as handle:
        handle.write("#!/bin/sh\nexit 0\n")

    os.chmod(path, 0o700)

    return path


class BinaryTest(unittest.TestCase):
    def test_variable_preferred_to_path(self) -> None:
        named = executable("migr")

        self.assertEqual(found(Environment(named=named, path=["/usr/local/bin"])), named)

    def test_path_is_second_rung(self) -> None:
        directory = tempfile.mkdtemp(prefix="migr-ladder-")
        path = os.path.join(directory, "migr")

        with open(path, "w", encoding="utf-8") as handle:
            handle.write("#!/bin/sh\nexit 0\n")
        os.chmod(path, 0o700)

        self.assertEqual(found(Environment(named=None, path=[directory])), path)

    def test_neither_rung_names_both(self) -> None:
        with self.assertRaises(NoBinaryError) as caught:
            found(Environment(named=None, path=["/nowhere/at/all"]))

        for phrase in (BINARY_VAR, "PATH"):
            self.assertIn(phrase, str(caught.exception))

    def test_variable_naming_non_executable(self) -> None:
        directory = tempfile.mkdtemp(prefix="migr-ladder-")
        unrunnable = os.path.join(directory, "migr")

        with open(unrunnable, "w", encoding="utf-8") as handle:
            handle.write("not a program")
        os.chmod(unrunnable, 0o600)

        for named, says in [
            ("", "set to nothing"),
            (os.path.join(directory, "absent"), "not there"),
            (directory, "not an executable"),
            (unrunnable, "not an executable"),
        ]:
            with self.assertRaises(NoBinaryError) as caught:
                found(Environment(named=named, path=[directory]))
            self.assertIn(says, str(caught.exception))

    def test_ambient_reads_environment(self) -> None:
        before = os.environ.get(BINARY_VAR)
        named = executable("migr")
        os.environ[BINARY_VAR] = named

        try:
            self.assertEqual(ambient().named, named)
            self.assertEqual(found(ambient()), named)
        finally:
            if before is None:
                os.environ.pop(BINARY_VAR, None)
            else:
                os.environ[BINARY_VAR] = before


if __name__ == "__main__":
    unittest.main()
