"""Create the books table and its foreign key to authors, which SQLite performs by rebuilding."""

from migr import t


def up(s):
    (
        s.create_table("books")
        .column("id", t.int64())
        .column("author_id", t.int64())
        .column("title", t.string(255))
        .primary_key("id")
        .apply()
    )
    (
        s.table("books")
        .add_foreign_key("fk_books_author", ["author_id"], "authors", ["id"])
        .on_delete("cascade")
        .apply()
    )
