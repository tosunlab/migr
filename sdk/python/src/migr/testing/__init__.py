"""migr.testing -- the three helpers for testing a migration written against this SDK.

Its own subpackage rather than part of migr, so the library a migration imports does not carry test
helpers, and neither does what the runtime loads. The three are the ones CLAUDE.md section 8 requires:
capture the IR a migration emits, report how it is undone, and drive the real migr binary over a
throwaway project.
"""

from __future__ import annotations

from .binary import BINARY_NAME, BINARY_VAR, Environment, NoBinaryError, ambient, found
from .capture import (
    Capture,
    Document,
    Line,
    PLACEHOLDER,
    Reversed,
    Stage,
    Statement,
    UnstagedError,
    answer,
    capture,
    capture_down,
    documents,
    reversal,
)
from .project import (
    Applied,
    CACHE_DIR,
    Counts,
    Entry,
    Failure,
    Finding,
    Options,
    Project,
    Report,
    Run,
    Skipped,
    Status,
    Unchecked,
    project,
    render,
    table,
)

__all__ = [
    "Applied",
    "BINARY_NAME",
    "BINARY_VAR",
    "CACHE_DIR",
    "Capture",
    "Counts",
    "Document",
    "Entry",
    "Environment",
    "Failure",
    "Finding",
    "Line",
    "NoBinaryError",
    "Options",
    "PLACEHOLDER",
    "Project",
    "Report",
    "Reversed",
    "Run",
    "Skipped",
    "Stage",
    "Statement",
    "Status",
    "Unchecked",
    "UnstagedError",
    "ambient",
    "answer",
    "capture",
    "capture_down",
    "documents",
    "found",
    "project",
    "render",
    "reversal",
    "table",
]
