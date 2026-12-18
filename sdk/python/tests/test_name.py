"""Ported from sdk/typescript/src/name.test.ts, adapted to the Python extension (.py)."""

from __future__ import annotations

import os
import re
import unittest
from pathlib import Path

from migr.error import MigrationError
from migr.name import EXTENSIONS, Named, foreign, is_version, parse_name

_ENGINE = Path(__file__).resolve().parents[3]


def _refusal(test: unittest.TestCase, file: str) -> MigrationError:
    """_refusal reads a filename the grammar is expected to refuse, returning what it refused it with."""
    try:
        parse_name(file)
    except MigrationError as thrown:
        return thrown

    test.fail(f"{file} was accepted as a migration filename")
    raise AssertionError


class NameTest(unittest.TestCase):
    """NameTest holds the filename grammar to docs/ir.md and the engine's routing."""

    def test_a_filename_is_version_name_and_a_loaded_extension(self) -> None:
        for extension in EXTENSIONS:
            self.assertEqual(
                parse_name(f"20260727T153000_add_users{extension}"),
                Named(
                    version="20260727T153000",
                    name="add_users",
                    file=f"20260727T153000_add_users{extension}",
                ),
            )

    def test_the_extension_decides_the_runtime(self) -> None:
        for file in ["20260727T153000_add_users.go", "20260727T153000_add_users.ts"]:
            self.assertEqual(_refusal(self, file).code, "malformed_name")

        self.assertRegex(_refusal(self, "20260727T153000_add_users").args[0], "no extension at all")

    def test_a_version_is_a_real_utc_instant(self) -> None:
        self.assertRegex(_refusal(self, "20260230T000000_add_users.py").args[0], "not a UTC instant")
        self.assertRegex(_refusal(self, "20260227T250000_add_users.py").args[0], "not a UTC instant")
        self.assertRegex(_refusal(self, "20261327T153000_add_users.py").args[0], "not a UTC instant")
        self.assertEqual(parse_name("20240229T235959_add_users.py").version, "20240229T235959")

    def test_a_version_not_the_shape_is_refused_as_the_shape(self) -> None:
        self.assertRegex(_refusal(self, "2026-07-27_add_users.py").args[0], "YYYYMMDDThhmmss")
        self.assertRegex(_refusal(self, "v1_add_users.py").args[0], "YYYYMMDDThhmmss")
        self.assertRegex(_refusal(self, "_add_users.py").args[0], "no version before its first _")

    def test_a_name_is_lowercase_words_joined_by_single_underscores(self) -> None:
        self.assertRegex(_refusal(self, "20260727T153000_addUsers.py").args[0], '"U"')
        self.assertRegex(_refusal(self, "20260727T153000_add-users.py").args[0], '"-"')
        self.assertRegex(
            _refusal(self, "20260727T153000_add__users.py").args[0], "leading, trailing, or doubled _"
        )
        self.assertRegex(
            _refusal(self, "20260727T153000_add_users_.py").args[0], "leading, trailing, or doubled _"
        )
        self.assertRegex(
            _refusal(self, "20260727T153000.py").args[0], "no _ separating a version from a name"
        )
        self.assertRegex(_refusal(self, "20260727T153000_.py").args[0], "no name after its version")

    def test_a_dotted_name_is_not_a_migration(self) -> None:
        self.assertRegex(_refusal(self, "20260727T153000_add_users.d.py").args[0], r'"\."')

    def test_every_refusal_names_the_grammar(self) -> None:
        refused = _refusal(self, "20260727T153000_addUsers.py")
        self.assertRegex(refused.args[0], r"<YYYYMMDDThhmmss>_<snake_case name>\(\.py\)")
        self.assertEqual(refused.file, "20260727T153000_addUsers.py")

    def test_a_well_formed_migration_in_another_extension_is_another_runtimes(self) -> None:
        for file in [
            "20260727T153000_add_users.go",
            "20260727T153000_add_users.sql",
            "20260727T153000_add_users.ts",
        ]:
            self.assertTrue(foreign(file), f"{file} is another runtime's migration")

        for file in [
            "README.md",
            "20260727T153000-add-users.go",
            "20260227T999999_add_users.go",
            "20260727T153000_addUsers.go",
            "20260727T153000_add_users",
            "20260727T153000_add_users.py",
        ]:
            self.assertFalse(foreign(file), f"{file} is not another runtime's migration")

    def test_a_version_is_refused_with_a_trailing_newline(self) -> None:
        self.assertFalse(is_version("20250101T000000\n"))
        self.assertRegex(
            _refusal(self, "20250101T000000\n_add_users.py").args[0], "YYYYMMDDThhmmss"
        )

    def test_a_version_of_full_width_digits_is_refused(self) -> None:
        self.assertFalse(is_version("\uff12\uff10\uff12\uff15\uff10\uff11\uff10\uff11T000000"))
        self.assertTrue(is_version("20250101T000000"))

    @unittest.skipUnless(
        (_ENGINE / "internal" / "source" / "python" / "template.go").exists(),
        "internal/source/python/template.go not written yet (PyGo owns it)",
    )
    def test_the_extensions_this_sdk_loads_are_the_ones_the_engine_routes(self) -> None:
        source = (_ENGINE / "internal" / "source" / "python" / "template.go").read_text(encoding="utf8")
        declared = re.search(r"var Exts = \[\]string\{([^}]*)\}", source)
        self.assertTrue(declared, "internal/source/python declares no Exts for the engine to route by")

        routed = []
        for each in declared.group(1).split(","):
            each = each.strip()
            if each == "":
                continue
            each = re.sub(r"^Ext$", '".py"', each)
            routed.append(__import__("json").loads(each))

        self.assertEqual(
            routed, list(EXTENSIONS), "the engine routes one set here and this SDK loads another"
        )


if __name__ == "__main__":
    unittest.main()
