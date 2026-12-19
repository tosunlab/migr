---
title: Python
---

# Writing migrations in Python

A Python migration is a module that describes the change through a schema builder from the
[`migr`](https://pypi.org/project/migr/) package. migr compiles what it describes for whichever
database it runs against, and derives the down from it unless you write one. The operations it emits
are byte for byte the ones the same migration written in Go or TypeScript would emit.

## Set up

```console
$ python3 -m venv .venv
$ .venv/bin/pip install migr
```

```yaml
# migr.yaml, in the project root
version: 1
migrations:
  dir: ./migrations
  language: python
databases:
  default:
    driver: postgres
    dsn: ${DATABASE_URL}
```

```console
$ migr create --lang python create_accounts
created migrations/20261023T120000_create_accounts.py
```

`--lang py` is the same thing. Once `migrations.language` is `python`, `migr create` writes Python
without the flag.

**How migr runs it:** it runs `<python> -m migr`, which loads each migration. The interpreter is the
project's own `.venv/bin/python` (`.venv\Scripts\python.exe` on Windows) when one is present, and
`python3` on `PATH` otherwise. Python 3.11 is the floor, and the `migr` package must be installed for
that interpreter; migr refuses an older Python or a missing package with the command that fixes it.
Nothing is typechecked. A migration is a plain `.py` module.

## Describing a change

```python
from migr import call, t


def up(s):
    s.create_table("accounts").column("id", t.int64()).column(
        "email", t.string(255)
    ).column("created_at", t.timestamptz()).default(call("current_timestamp")).primary_key(
        "id"
    ).apply()
```

- **`s.create_table(name)`** builds a new table, with its primary key stated inline.
- **`s.table(name)`** changes one that exists, and **`s.view(name)`** a view.

Two conventions are built into the API:
- **a column is `NOT NULL` unless the chain says `.null()`;**
- **nothing is emitted until `.apply()`.** A chain built and never applied fails the migration.

A default value is a literal or a server function: `literal("free")` writes the value, `call("current_timestamp")`
calls the function. Both come from `migr`.

Types are logical, and each driver maps them to native ones: `t.string(n)`, `t.text()`,
`t.bool()`, `t.int16()`, `t.int32()`, `t.int64()`, `t.float32()`, `t.float64()`,
`t.decimal(p, s)`, `t.uuid()`, `t.json()`, `t.timestamp()`, `t.timestamptz()`, `t.date()`,
`t.time()`, `t.binary()`, `t.enum(*values)` and `t.array(of)`.

## Indexes, comments and generated columns

An index can cover some rows only, can be keyed on expressions, and can be unique. The predicate
and each expression are your database's own SQL, embedded as written:

```python
from migr import expr, key


def up(s):
    s.table("accounts").add_index("uq_accounts_live_email", "email").where(
        "deleted_at IS NULL"
    ).unique().add_index_on(
        "idx_accounts_email_lower", key("tenant_id"), expr("lower(email)")
    ).comment_column("email", "where receipts go").apply()
```

A unique key over plain columns that covers every row is `add_unique`, so `.unique()` needs a
`.where()` or an expression key. A new table or column takes its comment inline with
`.commented("…")`. MySQL and MariaDB have no partial indexes, MariaDB has no expression keys, and
SQLite stores no comments; each refuses the operation with the reason rather than building less
than you asked for. `drop_index(...).was(...)` takes an `IndexDef` recording the index: `columns`
for a plain index, or `columns`/`keys`, `where` and `unique` for the rest.

A generated column is computed by the database from the rest of the row, either kept with it
(`.generated_stored()`) or computed on every read (`.generated_virtual()`):

```python
from migr import t


def up(s):
    s.table("accounts").add_column("email_domain", t.string(255)).null().generated_stored(
        "lower(split_part(email, '@', 2))"
    ).apply()
```

It takes no default, and no migration can write into it or alter it in place: change one by
dropping it and adding it back. PostgreSQL 16 and 17 have no virtual generated columns, and adding a
stored one rewrites the table on PostgreSQL, MySQL and SQLite, which its lock verdict says.

## Identity columns

An identity column numbers itself from a counter the database keeps. `.identity()` keeps a value an
insert gives and assigns one it omits; `.identity_always()` assigns every value and refuses one an
insert gives. It numbers a `t.int16()`, `t.int32()` or `t.int64()` column only, always holds a value,
and takes no default:

```python
from migr import t


def up(s):
    s.create_table("tickets").column("id", t.int64()).identity().column(
        "title", t.string(255)
    ).primary_key("id").apply()
```

Only PostgreSQL accepts `.identity_always()`; MySQL, MariaDB and SQLite refuse it with the reason.
MySQL and MariaDB need the identity column to lead the primary key, and SQLite needs it to be an int64 that is the
table's sole primary-key column. Adding an identity column to an existing table works on PostgreSQL
only.

## Sequences

A stand-alone sequence is a named counter your application draws numbers from, such as invoice
numbers. Its attributes are integers, since a sequence counts in 64 bits:

```python
from migr import SequenceDef

created = SequenceDef(start=1000, cache=20)
stepped = SequenceDef(start=1000, increment=10, cache=20)


def create_invoices(s):
    s.sequence("invoice_numbers").create(created).apply()


def step_invoices(s):
    s.sequence("invoice_numbers").alter(stepped).was(created).apply()
```

An attribute you leave out takes migr's own default, the same on every database: it counts up by 1
from 1, caches 1 value, and fails rather than wrapping past its last value. `.alter()` states the
whole new definition rather than a change to it, and never moves the value the sequence has
reached. `.drop().was(...)` records the definition so the drop can be undone, which starts the
counter over. PostgreSQL and MariaDB hold sequences; MySQL and SQLite have none and refuse all three
operations with the reason.

## Extensions

An extension is a package of types and functions the database ships, such as PostgreSQL's
`pgcrypto` or `hstore`:

```python
def install_crypto(s):
    s.extension("pgcrypto").create().apply()
    s.extension("hstore").create_version("1.4").apply()


def retire_hstore(s):
    s.extension("hstore").drop().was("1.4").apply()
```

`.create()` installs the server's default version and accepts whichever version is installed later,
so an upgrade made on the server reads as no change; `.create_version()` pins one.
`.drop().was(version)` records the installed version so the drop can be undone at exactly that
version, or `.was_default()` reinstalls the server's default; a table the extension installed comes
back empty. `migr diff` never changes an installed extension's version. Only PostgreSQL has
extensions; MySQL, MariaDB and SQLite refuse both operations with the reason.

## The down

There are three ways a migration can be undone, and it uses exactly one of them:

- **Derived.** Define no `down`, and migr inverts what `up` emitted. `migr validate` warns
  (`missing-down`) because the inverse is computed when the rollback runs.
- **Authored.** Define a `down`. A drop records what it removes with `.was(...)`, so the drop can
  itself be reversed:

  ```python
  from migr import Column, columns, t


  def up(s):
      s.table("accounts").add_column("nickname", t.string(64)).null().add_index(
          "idx_accounts_nickname", "nickname"
      ).apply()


  def down(s):
      s.table("accounts").drop_index("idx_accounts_nickname").was(
          columns("nickname")
      ).drop_column("nickname").was(
          Column(name="nickname", type=t.string(64), nullable=True)
      ).apply()
  ```

- **Declared irreversible**, with a module-level `irreversible = "the reason"` in place of a `down`.
  A rollback halts before its first statement and prints the reason. Defining both is refused when
  the module loads.

## Chains and multiple statements

A chain keeps extending off the same `s.table(...)` or `s.create_table(...)` until `.apply()` sends
it. A migration that needs two tables, or an operation that can't share one statement, calls `.apply()`
once per group:

```python
def up(s):
    s.create_table("teams").column("id", t.int64()).primary_key("id").apply()
    s.table("accounts").add_column("team_id", t.int64()).null().apply()
```

## Asking the database

```python
from migr import literal, t

irreversible = "the tiers written after it ran are not recorded anywhere a rollback could restore them from"


def up(s):
    counted = s.query("SELECT count(*) FROM accounts")

    tier = s.table("accounts").add_column("tier", t.string(16))
    if counted.rows[0][0] != "0":
        tier.default(literal("free"))

    tier.apply()
```

- **Every value is a string or `None`**, never a number: a 64-bit integer doesn't survive a JSON
  number. `query` returns an object whose `.columns` names the columns and whose `.rows` holds the
  rows, each a list of strings or `None`.
- **A read runs against the database as it is now.** So `migr plan` over a queue where an earlier
  pending migration creates the table fails on the read. Apply up to that point first
  (`migr up --to <version>`).
- **The placeholder is the engine's own:** `$1` on PostgreSQL, `?` on MySQL and SQLite.
  `s.info().driver` says which.

`s.exec(sql)` sends a statement the builder can't express. It runs outside the migration's
transaction, `migr plan` records it instead of running it, and a migration that calls it must define
its down.

## Raw SQL and statements outside a transaction

`s.raw(driver, sql)` emits SQL for one named driver; it never runs on another. `.no_transaction()`
on the statement runs it on its own, outside the migration's transaction, which is what an index
built without blocking writes needs:

```python
def up(s):
    s.raw(
        "postgres", "CREATE INDEX CONCURRENTLY idx_accounts_nickname ON accounts (nickname)"
    ).no_transaction().apply()


def down(s):
    s.raw("postgres", "DROP INDEX CONCURRENTLY idx_accounts_nickname").no_transaction().apply()
```

`raw` is destructive as far as migr can tell, since it can't read what the SQL does, so `migr up`
refuses it unless `--allow-destructive raw` (or the config) permits it.

## Data migrations and phased changes

`.backfill(...)`, `.copy_into(...)` and `.transform(...)` write rows, in chunks when the migration
holds nothing else:

```python
from migr import literal, t

irreversible = "every operation here writes rows, and what they replaced is recorded nowhere"


def up(s):
    s.table("people").backfill("nickname", t.string(64), literal("anonymous")).transform(
        "email_key", t.string(255), "email", "lower"
    ).copy_into(
        "people_archive", {"from": "id", "to": "id"}, {"from": "email", "to": "email"}
    ).apply()
```

`replace_column` changes a column through four migrations, each assigning one phase to the module's
`migration`:

```python
from migr import replace_column, t

migration = replace_column("users", "email", t.string(255)).with_(t.string(320)).expand()
```

The phases are `.expand()`, `.backfill()`, `.swap()` and `.contract()`, applied a deploy apart; the
builder also carries `.was_null()`, `.was_default(...)`, `.rename_to(...)`, `.default(...)` and
`.through(fn)` for a rename or a value conversion. A module that assigns `migration` defines none of
the `up`/`down`/`irreversible` names, and one that defines them assigns no `migration`; either mix is
refused when the module loads. The
[zero-downtime guide](../zero-downtime.md#6-changing-a-column-across-deploys) explains the sequence
and `--release`.

## Large tables

`online = SHADOW_TABLE` performs the migration through a shadow copy of its table, which you cut over
with `migr cutover` once it's in sync:

```python
from migr import SHADOW_TABLE, columns

online = SHADOW_TABLE


def up(s):
    s.table("people").add_index("idx_people_region", "region").apply()


def down(s):
    s.table("people").drop_index("idx_people_region").was(columns("region")).apply()
```

## Dependencies and squashing

A migration runs after the versions it names in a module-level `dependencies` list, over and above
the timestamp order:

```python
dependencies = ["20260727T120001"]
```

A `replaces` list records the versions a squash folds in, so a database that ran them treats the
squash as applied:

```python
replaces = ["20260101T090000", "20260102T090000"]
```

## Declaring the schema

A declared schema is a module in the schema directory that defines `declare`, taking the same builder
a migration's `up` takes:

```python
from migr import t


def declare(s):
    s.create_table("teams").column("id", t.int64()).column("name", t.string(64)).primary_key(
        "id"
    ).apply()
```

`migr diff --from-schema` compares the schema your migrations build with the declared one and writes
the Python migration that closes the gap. `migr diff` against a live database writes the same
migration from the schema the database holds.

## Testing

`migr.testing` has these helpers:
- **`capture`** reports what a migration's `up` emits;
- **`capture_down`** reports what an authored `down` emits, refusing one that authors none;
- **`reversal`** reports how a migration is undone, capturing every half it has;
- **`answer`** builds what a staged read returns, every value the server's own text;
- **`project`** builds a throwaway project and drives the real `migr` binary against it.

Each of `capture`, `capture_down` and `reversal` takes a `Migration`. A migration file's name starts
with its version, so it is not an importable module name; read the file through
`from_directory`, which imports every migration in a directory and hands back each as a `Migration`:

```python
from migr.directory import from_directory

MIGRATIONS = from_directory("migrations")
m = MIGRATIONS.lookup("20261023T120100").migration   # or MIGRATIONS.all() for every one, in order
```

**Tests don't go in the migrations directory**, which accepts only migrations. Put them anywhere
else and run them against a recording host that reaches no database:

```python
# tests/test_migrations.py, run with `python3 -m unittest`
import unittest

from migr import AddColumn, Column, literal, t
from migr.directory import from_directory
from migr.testing import Stage, answer, capture, reversal

MIGRATIONS = from_directory("migrations")
accounts = Stage(reads={"SELECT count(*) FROM accounts": answer(["count"], ["3"])})


class Migrations(unittest.TestCase):
    def test_add_nickname_adds_a_column_and_its_index(self):
        m = MIGRATIONS.lookup("20261023T120100").migration
        self.assertEqual(capture(m).kinds(), ["add_column", "add_index"])

    def test_add_tier_defaults_where_accounts_exist(self):
        m = MIGRATIONS.lookup("20261023T120200").migration
        capture(m, accounts).is_(
            AddColumn(
                table="accounts",
                column=Column(name="tier", type=t.string(16), default=literal("free")),
            )
        )

    def test_add_tier_cannot_be_undone(self):
        m = MIGRATIONS.lookup("20261023T120200").migration
        self.assertEqual(reversal(m, accounts).undo, "declared")
```

- **`capture(m, stage)`** returns a value whose `.kinds()` names each operation, whose `.is_(*ops)`
  holds it to emitting exactly those operations (comparing the encoded documents, so member order
  counts), and whose `.operations`, `.reads`, `.statements` and `.logs` hold the rest.
- **The `Stage`** is a dataclass, not a dict: `reads` keyed by the exact SQL, `mode` (`"plan"` or
  `"apply"`), `info` for what `s.info()` returns, and `affected`/`verdicts` for the other callbacks. A
  read, capability or `info()` the stage leaves unanswered is **refused** rather than answered empty,
  so a test never takes a branch by accident.
- **`reversal(m, stage)`** reports `.undo` (`"derived"`, `"authored"` or `"declared"`), the `.reason`
  an irreversible migration declares, and the `.up` and `.down` captures.

For a test that the migration actually runs and that its rollback leaves nothing behind, `project`
drives the real binary against a throwaway database:

```python
from migr.testing import Options, project

p = project(Options(dir="migrations", driver="sqlite"))
try:
    p.up()
    p.round_trip()                 # up, down, up, down; fails if the rollback leaves residue
    assert p.validate().problems == []
finally:
    p.remove()
```

`project` needs the `migr` binary on `PATH` (or `Options(binary=...)`), and fails rather than
skipping when it finds none; `found()` answers whether one is there without starting anything.

The package's [README](../../sdk/python/README.md) is the full reference: every builder call, how a
migration is loaded, and what each helper returns.

## What `migr validate` checks

`migr validate` loads every migration without running it and reports, per migration:
- **`missing-down`** (warn), a migration with a derived down;
- a **destructive operation** (`drop_table`, `drop_column`, `drop_view`, a narrowing `alter_column`,
  `raw`, `data_transform`) that no `--allow-destructive` permits;
- a **lock cost** above `safety.max_lock_impact` under `--require-safe`;
- a migration that **builds a chain and never applies it**, or defines a contradictory shape (both a
  `down` and `irreversible`, both `migration` and the other names).

A module may also define a `validate` function for a self-check the loader runs when it loads the
migration.

## Example project

[`examples/python-sqlite`](../../examples/python-sqlite/README.md) is a Python project on SQLite with
an authored down, a data migration, and tests using `migr.testing`.
