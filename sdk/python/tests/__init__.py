"""Tests for the migr Python SDK, run against the source tree rather than an installed copy."""

import pathlib
import sys

_SOURCE = str(pathlib.Path(__file__).resolve().parent.parent / "src")

if _SOURCE not in sys.path:
    sys.path.insert(0, _SOURCE)
