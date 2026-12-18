"""python -m migr serves this process as a migr runtime and exits with its status."""

from __future__ import annotations

import sys

from .main import main

if __name__ == "__main__":
    sys.exit(main())
