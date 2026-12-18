"""Declaring the desired schema, as the counterpart to a migration.

A migration says what changes; a declaration says what the schema should be. A declared-schema file
is a module in the schema directory defining a module-level ``declare`` function, which the loader
runs in filename order with the same Schema a migration gets.
"""

from __future__ import annotations

from typing import Callable

from .schema import Schema

Declaration = Callable[[Schema], None]
"""Declaration describes part of the desired schema, emitting through the Schema it is given."""
