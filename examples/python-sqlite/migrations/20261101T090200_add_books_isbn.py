"""Add a unique isbn to books, declaring the migration that created the table as a dependency."""

from migr import t

dependencies = ["20261101T090100"]


def up(s):
    (
        s.table("books")
        .add_column("isbn", t.string(32)).null()
        .apply()
    )
    (
        s.table("books")
        .add_unique("uq_books_isbn", "isbn")
        .apply()
    )
