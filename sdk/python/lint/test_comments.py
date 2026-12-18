"""The Python comment lint holds sources to the two rules, ported from comments.test.ts."""

from __future__ import annotations

import os
import sys
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from comments import IN_BODY, LONG_DOC, check_source


def flagged(source: str, path: str = "fixture.py") -> list[str]:
    """flagged renders what the check finds in one source as line:kind pairs."""
    return [
        f"{f.line}:{'in-body' if f.message == IN_BODY else 'long-doc'}"
        for f in check_source(path, source)
    ]


class CommentsTest(unittest.TestCase):
    def test_a_comment_inside_any_function_body_is_a_violation(self) -> None:
        source = (
            "def f():\n"
            "    # in a declaration\n"
            "    return 1\n"
            "\n"
            "\n"
            "class C:\n"
            "    def m(self):\n"
            "        def inner():\n"
            "            # in a nested function\n"
            "            return 2\n"
            "\n"
            "        value = inner()  # trailing a statement\n"
            "        return value\n"
        )
        self.assertEqual(flagged(source), ["2:in-body", "9:in-body", "12:in-body"])

    def test_directives_may_sit_in_a_body_and_a_string_is_not_a_comment(self) -> None:
        source = (
            "def f():\n"
            "    value = 1  # type: ignore\n"
            "    other = 2  # noqa: E501\n"
            '    pattern = "# not a comment"\n'
            '    text = """still # not a comment"""\n'
            "    return value + other + len(pattern) + len(text)\n"
        )
        self.assertEqual(flagged(source), [])

    def test_a_docstring_longer_than_one_line_is_a_violation(self) -> None:
        source = (
            "def f():\n"
            '    """f is a function\n'
            '    described over two lines.\n'
            '    """\n'
            "    return 1\n"
            "\n"
            "\n"
            "class C:\n"
            '    """C is one line."""\n'
            "\n"
            "    def m(self):\n"
            '        """m runs\n'
            '        onto a second."""\n'
            "        return 2\n"
        )
        self.assertEqual(flagged(source), ["2:long-doc", "12:long-doc"])

    def test_module_header_and_module_level_comments_are_not_flagged(self) -> None:
        source = (
            '"""A module header docstring runs\n'
            "as long as it needs to, over many lines.\n"
            '"""\n'
            "\n"
            "import os\n"
            "\n"
            "# Prose about what follows, at module level, is not a function body.\n"
            "\n"
            "\n"
            "def f(path):\n"
            '    """f joins a path."""\n'
            "    return os.path.join(path, path)\n"
        )
        self.assertEqual(flagged(source), [])


if __name__ == "__main__":
    unittest.main()
