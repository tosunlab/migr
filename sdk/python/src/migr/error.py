"""The two errors this SDK raises: one for a refused operation, one for a refused migration."""

from __future__ import annotations

from typing import Optional

MigrationErrorCode = str
"""MigrationErrorCode is every reason a module cannot be read as the migration its filename names."""

MIGRATION_ERROR_CODES: tuple[str, ...] = (
    "malformed_name",
    "not_loadable",
    "no_migration",
    "ambiguous_module",
    "both_directions",
    "no_reason",
    "bad_member",
    "duplicate",
)
"""MIGRATION_ERROR_CODES lists every reason a module is not the migration its filename names."""


class OperationError(Exception):
    """OperationError reports an operation or a logical type the engine would refuse as IR."""

    operation: Optional[str]

    def __init__(self, message: str, operation: Optional[str] = None) -> None:
        """Builds one refusal, naming the operation it is about when the emit knows which."""
        super().__init__(message)
        self.operation = operation


class MigrationError(Exception):
    """MigrationError reports a migration this SDK will not load, and which rule refused it."""

    code: MigrationErrorCode
    file: Optional[str]

    def __init__(
        self,
        code: MigrationErrorCode,
        file: Optional[str],
        message: str,
    ) -> None:
        """Builds one refusal, naming the rule and the file it was found in."""
        super().__init__(message)
        self.code = code
        self.file = file
