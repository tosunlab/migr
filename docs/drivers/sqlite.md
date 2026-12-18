---
title: SQLite
---

# SQLite

`driver: sqlite`. The engine is linked into the `migr` binary (pure Go, no C library), so the SQLite
version is a fact about the build rather than about your database, and every session migr opens has
it.

```yaml
databases:
  default:
    driver: sqlite
    dsn: ./app.db                 # a file path; an empty DSN is refused
```

A relative path is read against the directory holding `migr.yaml`, as `migrations.dir` is, not
against the directory you run migr from. So `migr --config ../app/migr.yaml status` opens
`../app/app.db`. This holds for a bare path and for a `file:` URI, and keeps the query string. An
absolute path, `:memory:`, and a URI with `mode=memory` are used as written.

An empty DSN is refused: SQLite reads one as a private temporary database deleted on exit, so every
migration would apply to a file nobody can find. `:memory:` is allowed, for tests.

## How a migration runs

- **One transaction per migration, begun `IMMEDIATE`.** SQLite's DDL is transactional. Taking the
  write lock at `BEGIN` waits for it under `busy_timeout`, where a deferred transaction in WAL mode
  could fail at its first write.
- **migr owns three pragmas, sets them on every session, and reads them back:**
  - `foreign_keys = ON`, so a migration that breaks referential integrity fails rather than leaving
    dangling rows;
  - `busy_timeout = safety.lock_timeout`, so every statement waits for the write lock, but never
    without a bound;
  - `query_only`, switched on for the length of each of a migration's own reads.

  A DSN that sets one of them is refused, naming it.
- **`journal_mode` is left as you set it.** WAL lets readers keep reading during a migration, but
  it's a durable change to your database file, so it's yours to make.
- **The migration lock is an `flock`** on a lock file beside the database. The kernel releases it if
  migr dies, so a crash never wedges the database. The placeholder is `?`.

## Emulated operations

SQLite can't alter a column or add or drop a constraint in place, so seven operations are performed
by a **table rebuild**: hold every row aside, drop the old table, create the new shape, and copy the
rows back, all in one transaction. Each rebuild is compiled against the table as it stands at that
point in the run, so it preserves the checks, foreign keys and indexes nothing in the operation
mentions. `migr plan` marks each
emulated operation `→` and expands the first one exactly. `migr validate` reports them `unchecked`,
because it opens no database. A migration holding one can't be resumed part way.

## What it can't do

- **No shadow tables.** SQLite has no replication log to read, so `online: shadow_table` is refused
  before anything is created.
- **Every change takes the database's one write lock.** Even `create_table` is `brief_exclusive`,
  because a single lock covers the whole file. On a busy database, keep `safety.lock_timeout` short.
- **No rebuild under another table's cascading key.** Dropping a table fires `ON DELETE CASCADE`,
  `SET NULL` and `SET DEFAULT` on every table whose foreign key names it, even inside a transaction,
  so a rebuild is refused while another table references this one that way. Drop that key, run the
  migration, and add the key back. A table whose key references itself is rebuilt normally.
- **A primary key makes its columns NOT NULL.** SQLite on its own lets a key column that isn't an
  `INTEGER PRIMARY KEY` hold NULL, more than once. migr declares the key's columns NOT NULL, inline
  or through `add_primary_key`, as every other engine does. So `add_primary_key` over a column that
  already holds a NULL fails and leaves the table as it was. An `INTEGER PRIMARY KEY` still fills in
  an id when you insert none.

## What the catalog can't say

- **`int16`, `int32` and `int64`** all declare as `integer`, and **`float32`** as a real, so a column
  read back is a guess between them, and `migr diff` refuses to act on a guess.
- **A `decimal` reads back as a float** in a migration's own read, because SQLite stores it with REAL
  affinity.
- **An `enum`** is an unnamed `CHECK (c IN (…))`, which is how it is recognized again.

## What it costs: capabilities and lock impact

<!-- migr:lock-table sqlite -->
| Operation | Support | Declared cost | Cost as migr runs it | Zero-downtime |
|---|---|---|---|---|
| create_table | native | `brief_exclusive` | `brief_exclusive` | yes |
| drop_table | native | `long_exclusive` | `long_exclusive` | **no** |
| rename_table | native | `brief_exclusive` | `brief_exclusive` | yes |
| add_column, nullable, no default | native | `brief_exclusive` | `brief_exclusive` | yes |
| add_column, constant default | native | `brief_exclusive` | `brief_exclusive` | yes |
| add_column, default evaluated per row (uuid) | unsupported | — | — | — |
| add_column, generated stored | emulated (table rebuild) | `table_rewrite` | `table_rewrite` | **no** |
| add_column, generated virtual | native | `brief_exclusive` | `brief_exclusive` | yes |
| add_column, enum | native | `brief_exclusive` | `brief_exclusive` | yes |
| drop_column | native | `table_rewrite` | `table_rewrite` | **no** |
| rename_column | native | `brief_exclusive` | `brief_exclusive` | yes |
| alter_column, change type | emulated (table rebuild) | `table_rewrite` | `table_rewrite` | **no** |
| alter_column, set NOT NULL | emulated (table rebuild) | `table_rewrite` | `table_rewrite` | **no** |
| alter_column, drop NOT NULL | emulated (table rebuild) | `table_rewrite` | `table_rewrite` | **no** |
| alter_column, set default | emulated (table rebuild) | `table_rewrite` | `table_rewrite` | **no** |
| alter_column, drop default | emulated (table rebuild) | `table_rewrite` | `table_rewrite` | **no** |
| alter_column, enum append | emulated (table rebuild) | `table_rewrite` | `table_rewrite` | **no** |
| alter_column, enum remove | emulated (table rebuild) | `table_rewrite` | `table_rewrite` | **no** |
| add_index | native | `long_exclusive` | `long_exclusive` | **no** |
| add_index, partial | native | `long_exclusive` | `long_exclusive` | **no** |
| add_index, expression | native | `long_exclusive` | `long_exclusive` | **no** |
| add_index, unique partial | native | `long_exclusive` | `long_exclusive` | **no** |
| add_index, unique expression | native | `long_exclusive` | `long_exclusive` | **no** |
| drop_index | native | `long_exclusive` | `long_exclusive` | **no** |
| add_foreign_key | emulated (table rebuild) | `table_rewrite`; `brief_exclusive` from a table the migration creates | `table_rewrite` | from a table the migration creates |
| drop_foreign_key | emulated (table rebuild) | `table_rewrite` | `table_rewrite` | **no** |
| add_unique | native | `long_exclusive` | `long_exclusive` | **no** |
| drop_unique | native | `long_exclusive` | `long_exclusive` | **no** |
| add_check | emulated (table rebuild) | `table_rewrite` | `table_rewrite` | **no** |
| drop_check | emulated (table rebuild) | `table_rewrite` | `table_rewrite` | **no** |
| add_primary_key | emulated (table rebuild) | `table_rewrite` | `table_rewrite` | **no** |
| drop_primary_key | emulated (table rebuild) | `table_rewrite` | `table_rewrite` | **no** |
| create_view | native | `brief_exclusive` | `brief_exclusive` | yes |
| create_view, or replace | native | `brief_exclusive` | `brief_exclusive` | yes |
| drop_view | native | `brief_exclusive` | `brief_exclusive` | yes |
| set_comment | unsupported | — | — | — |
| create_sequence | unsupported | — | — | — |
| create_sequence, defaults | unsupported | — | — | — |
| create_sequence, descending | unsupported | — | — | — |
| drop_sequence | unsupported | — | — | — |
| alter_sequence | unsupported | — | — | — |
| create_extension | unsupported | — | — | — |
| create_extension, default version | unsupported | — | — | — |
| drop_extension | unsupported | — | — | — |
| raw | native | `unknown` | `unknown` | **no** |
| data_copy | native | `long_exclusive` | `long_exclusive` | **no** |
| data_backfill | native | `table_rewrite` | `table_rewrite` | **no** |
| data_transform | native | `table_rewrite` | `table_rewrite` | **no** |

Refused on this server:

- **add_column, default evaluated per row (uuid)**: column "nickname" defaults to uuid(), and SQLite links no UUID function: the extension that provides one is not compiled into this library. The hex(randomblob()) idiom would write a generator into the schema rather than name one, so this driver refuses instead -- generate the value in the application, or use string(36)
- **set_comment**: SQLite stores no comment on a table or a column: its catalog keeps a table's CREATE statement and nothing beside it, so a comment written into that text would be read back as nothing and the next diff would propose it again
- **create_sequence**: SQLite has no stand-alone sequence: the only counter it keeps is the one AUTOINCREMENT gives a single table's rowid, in sqlite_sequence, which no name addresses and no statement can draw a value from
- **create_sequence, defaults**: SQLite has no stand-alone sequence: the only counter it keeps is the one AUTOINCREMENT gives a single table's rowid, in sqlite_sequence, which no name addresses and no statement can draw a value from
- **create_sequence, descending**: SQLite has no stand-alone sequence: the only counter it keeps is the one AUTOINCREMENT gives a single table's rowid, in sqlite_sequence, which no name addresses and no statement can draw a value from
- **drop_sequence**: SQLite has no stand-alone sequence: the only counter it keeps is the one AUTOINCREMENT gives a single table's rowid, in sqlite_sequence, which no name addresses and no statement can draw a value from
- **alter_sequence**: SQLite has no stand-alone sequence: the only counter it keeps is the one AUTOINCREMENT gives a single table's rowid, in sqlite_sequence, which no name addresses and no statement can draw a value from
- **create_extension**: SQLite has no installed extension: a loadable extension is a shared library each connection loads for itself, which the database file does not record and no schema could read back. Load it where the application opens its connections
- **create_extension, default version**: SQLite has no installed extension: a loadable extension is a shared library each connection loads for itself, which the database file does not record and no schema could read back. Load it where the application opens its connections
- **drop_extension**: SQLite has no installed extension: a loadable extension is a shared library each connection loads for itself, which the database file does not record and no schema could read back. Load it where the application opens its connections
<!-- /migr:lock-table -->
