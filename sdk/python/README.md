# `migr` (Python SDK)

Write database migrations in Python and run them against any engine
[migr](https://github.com/emrebdr/migr) supports.

> **Pre-alpha.** A migration can be written and captured with this SDK, and run by the Python
> runtime (`python -m migr`). Pin an exact version and expect breaking changes.

```console
pip install migr
```

Install it into the project's virtual environment, the same `.venv` migr runs your migrations with:
`migr` spawns `<project>/.venv/bin/python -m migr` when that interpreter exists, and `python3` on
`PATH` otherwise. Python 3.11 or newer.

## Writing a migration

A migration is a module. `up` performs the change; everything else is a module-level name you add
when you need it:

```python
from migr import Column, literal, t


def up(s):
    s.table("users").add_column("tier", t.string(16)).default(literal("free")).apply()


def down(s):
    s.table("users").drop_column("tier").was(
        Column(name="tier", type=t.string(16), default=literal("free"))
    ).apply()


def validate():
    return None


dependencies = ["20260727T153000"]
```

`up` is the only required name. `down` (or `irreversible`), `validate`, and `dependencies` are
optional; a `.sql`-style comment is not how an option is spelled here, a module-level name is.

The loader reads exactly these module-level names: `up`, `down`, `validate`, `irreversible`,
`dependencies`, `online`, `replaces`, `phase`, and `migration`. Everything else a module imports or
defines is ignored, so helpers may live beside the migration.

### How a migration is undone

Every migration has both directions, and there are exactly three honest answers:

| What you write               | What migr does                             |
| ---------------------------- | ------------------------------------------ |
| `def down(s): ...`           | runs it                                    |
| `irreversible = "<reason>"`  | halts a rollback with **your** reason      |
| neither                      | derives the inverse from what `up` emitted |

A module that defines both `down` and `irreversible` is refused when it is loaded, because both
cannot be true. A migration that sends the database a statement itself has no inverse to derive, so
it owes one of the first two.

A `down` that emits nothing says there is nothing to undo, and the rollback is recorded with no
statement run. An `up` that emits nothing is still refused.

### `dependencies` is data, not a function

It is a list declared by the migration and never computed by one: a graph that could branch on live
data would let `migr plan` and `migr up` order the same migrations differently. The named style
spells every optional part as a plain module attribute for the same reason.

## Describing a change

Four chains, one per thing a change acts on, each ending in `apply()`:

```python
from migr import call, t


def up(s):
    s.create_table("users").column("id", t.uuid()).column("email", t.string(255)).column(
        "created_at", t.timestamptz()
    ).default(call("current_timestamp")).primary_key("id").apply()

    s.table("posts").add_foreign_key(
        "fk_posts_author", ["author_id"], "users", ["id"]
    ).on_delete("cascade").apply()
```

`s.table(name)` changes a table that already exists, `s.view(name)` a view, `s.sequence(name)` a
stand-alone sequence, `s.extension(name)` a database extension, and `s.raw(driver, sql)` is the
escape hatch for what the IR cannot express — it names one engine, so no other will run it.
`.no_transaction()` after a statement declares that it cannot run inside a transaction, as
`CREATE INDEX CONCURRENTLY` cannot.

**Nothing is emitted until `apply()`**, which sends the whole chain in one call and empties it, so
applying twice does not emit twice. A chain built without it emits nothing at all, and a migration
that reports success having changed nothing is refused, naming the object and counting what was
never applied.

Two rules are structural rather than documented, because two SDKs disagreeing about either would
emit different bytes for the same schema change:

- **a column is `NOT NULL`** unless the chain says `.null()`;
- **a new table states its key inline** (`create_table(...).primary_key(...)`) where an existing
  table states it as an operation (`table(...).add_primary_key(...)`). Different calls, so the wrong
  choice is not spellable.

The operations are exported too, and `s.apply(*ops)` takes them — a chain and a hand-written
operation emit the same bytes.

### Replacing a column

`replace_column` declares one column changed through four migrations: expand, backfill, swap,
contract. Each file assigns one phase to `migration` and restates the whole declaration, so an
applied file cannot change what it emits underneath its checksum:

```python
from migr import replace_column, t

migration = replace_column("users", "email", t.string(255)).with_(t.string(320)).expand()
```

| Phase        | Up                                                                            | Unsafe?                         |
| ------------ | ---------------------------------------------------------------------------- | ------------------------------- |
| `expand()`   | adds `email_next`, nullable whatever it ends as                              | its down, once an app writes it |
| `backfill()` | fills it from `email` through `through(...)`, `copy` by default, in chunks   | no                              |
| `swap()`     | relaxes `email`, tightens `email_next`, and renames them past each other     | yes, both ways                  |
| `contract()` | drops `email_old`; irreversible after `lower`/`upper`/`trim`, a copy-back after `copy` | yes                   |

`.rename_to(name)` ends the column under a new name instead, so swap renames nothing and contract
drops the original; `.via(...)` and `.retire(...)` override the two derived names. `.was_null()` and
`.was_default(...)` state what the column was before expand; `.null()` and `.default(...)` state what
the replacing column becomes. Each unsafe step logs a warning naming what it breaks for an app
version still serving, in plan mode too. Each phase declares itself a **step** of the change, waiting
on the one before it, so the four land a deploy apart under successive `--release` builds. A
hand-written migration declares the same with a `phase = {"change": ..., "name": ..., "after": ...}`.

### Running through a shadow table

A migration changing one large table sets `online = SHADOW_TABLE`, and migr performs it through a
copy of the table rather than as a plain `ALTER`: it copies the rows in chunks while reading the
table's writes from the server's replication log, holds the copy in sync until someone confirms the
cutover, then swaps the copy in. Any other value of `online` is refused when the file is loaded.

```python
from migr import SHADOW_TABLE, columns, t

online = SHADOW_TABLE


def up(s):
    s.table("people").add_index("idx_people_region", "region").apply()


def down(s):
    s.table("people").drop_index("idx_people_region").was(columns("region")).apply()
```

### Squashing older migrations

A squash folds several older migrations into one and declares the versions it folded in through
`replaces`, so every database reconciles its history against the same set rather than replaying the
originals:

```python
from migr import t

replaces = ["20260101T090000", "20260102T090000"]


def up(s):
    s.create_table("people").column("id", t.uuid()).primary_key("id").apply()
```

Each version must be a well-formed `YYYYMMDDThhmmss` timestamp, declared once, and older than the
squash itself; anything else is refused when the file is loaded.

### Logical types

`t` holds the eighteen logical types the IR defines, and a type **is** its canonical spelling:
`t.string(255)` is `"string(255)"`.

```text
t.uuid()                 -> "uuid"
t.decimal(10, 2)         -> "decimal(10,2)"
t.enum("draft", "live")  -> "enum(draft,live)"   # order is part of the type
t.array(t.string(255))   -> "array(string(255))"
```

What the type system can read from an argument it refuses where it is written — a length of `0`, a
fractional precision, an empty `enum`, a label listed twice.

## Asking the database

A migration is a program, not a document: it can ask the database a question and branch on the
answer. The callbacks beyond `apply` are plain, synchronous methods:

```python
from migr import t


def up(s):
    rows = s.query("SELECT count(*) AS n FROM users WHERE email IS NULL")

    if rows.rows and rows.rows[0][0] != "0":
        s.log("warn", "backfilling first", {"table": "users"})
        s.exec("UPDATE users SET email = '' WHERE email IS NULL")

    s.table("users").alter_column("email").not_null().was_nullable(True).apply()
```

**Every value a read returns is a string or `None`.** Not an integer, not a boolean — a 64-bit
integer does not survive a round trip through a JSON number, so convert from the string where you
know the column's type.

`s.query(sql, *args)` returns an object with `.columns` and `.rows`; `args` are bound, positional,
and in the **target engine's** placeholder style (`$1` on PostgreSQL, `?` on MySQL and SQLite), which
`s.info().driver` tells you. `s.exec(sql, *args)` sends a statement the IR cannot express: it is
recorded rather than run under `migr plan` (its result reports `executed` so a migration can tell it
is being previewed), it runs outside the transaction the operations run in, and the engine cannot
invert it or classify its lock impact. Reach for it last. `s.capability(op)` reports what the target
engine makes of one operation before you emit it. `s.log(level, message, fields)` reaches
`migr --json`'s log stream; anything the language itself prints goes to stderr, because stdout
carries protocol and nothing else.

## Declaring the desired schema

A migration says what changes; a declaration says what the schema should **be**. A schema file
defines a module-level `declare` function, handed the same `Schema` a migration is, run as an `up` in
plan mode so it emits byte-identical IR:

```python
from migr import t


def declare(s):
    s.create_table("users").column("id", t.uuid()).column(
        "email", t.string(255)
    ).primary_key("id").apply()
```

The schema lives in a directory of its own; `migr diff --from-schema` folds the migrations you
already have against it and writes the next migration. Each file holds one declaration, the
directory's files run in filename order, and a declaration reads nothing: the query path and
`s.exec` are refused while one runs.

## How a migration is loaded

Installing this package makes `python -m migr` the runtime migr spawns. It speaks the protocol over
its stdin and stdout and is the only thing that reads your migration files:

```console
$ ls migrations
20260727T153000_add_users.py  20260727T153100_add_teams.py
```

Each module is imported under a private name, never by adding the migrations directory to
`sys.path`, so a migration imports shared helpers from your package rather than from a sibling file.
Files whose name begins with `_` or `.` are skipped (`__init__.py`, `__pycache__`).

### The migrations directory holds migrations

It is flat, and everything in it is a migration. A filename the grammar refuses, or a `.py` file that
is not a migration, fails the command — and **every problem is reported at once** rather than the
first. A schema directory is the exception: there, a file defining `declare` is a declaration rather
than a problem. A well-formed migration in an extension this runtime does not load
(`20260727T153000_add_users.go`) belongs to another runtime and is skipped, because one directory may
hold more than one language.

## The version means something

The major version is the protocol version this SDK speaks: `1.x` speaks protocol 1. The engine and
the runtime still negotiate at `initialize`, so nothing reads this package's version to decide
behaviour. `migr.VERSION`, `migr.PROTOCOL_VERSION`, and `migr.IR_VERSION` report what this copy
emits.

## Testing a migration

`migr.testing` carries the helpers a migration's own tests use, so the library a migration imports
carries none of them. What separates them is who can answer the question.

**What IR did this half emit?** The SDK answers that alone, in this process, reaching nothing:

```python
from migr import Column, CreateTable, Migration, t
from migr.testing import capture

add_users = Migration(
    up=lambda s: s.create_table("users").column("id", t.uuid()).primary_key("id").apply()
)

c = capture(add_users)
c.is_(CreateTable(table="users", columns=[Column(name="id", type=t.uuid())], primary_key=["id"]))
```

`is_` renders what you expected through the SDK's own encoder and compares the documents, so member
order counts; `c.kinds()` is the looser assertion, and `c.operations`, `c.reads`, `c.statements` and
`c.logs` are there for anything else. A migration may read the database, so a `Stage` says what its
questions are answered with — a read, a capability, or `info()` the stage leaves unanswered is
**refused rather than guessed**, because an empty value answered in place of a missing one sends the
migration down a branch the test never meant to ask about:

```python
from migr import Migration, t
from migr.testing import Stage, answer, capture


def add_tier_up(s):
    s.query("SELECT count(*) FROM users")
    s.table("users").add_column("tier", t.string(16)).apply()


capture(
    Migration(up=add_tier_up),
    Stage(mode="plan", reads={"SELECT count(*) FROM users": answer(["count"], ["0"])}),
)
```

**How is this migration undone?** `reversal(m)` reports `undo` (`"authored"`, `"declared"` or
`"derived"`), the author's `reason` where one is declared, and `down`, which is empty exactly when the
engine derives the inverse. It inverts nothing — every inverse lives in the engine — and throws over
the one impossible rollback it can see: an up that sends statements of its own and authors no down.

**Does it run, and does the rollback leave anything behind?** That needs the engine, through
`migr.testing.project`, which drives the real binary against a throwaway database, runs `up`, checks
the reverse through `validate()`, and round-trips up/down/up/down to catch residue. It fails rather
than skipping when no binary is found; `found()` answers the same question without starting anything.

## Working on it

```console
python -m unittest discover -s sdk/python/tests -t sdk/python   # the suite
python sdk/python/lint/comments.py sdk/python/src               # the comment rules
```

Python 3.11 or newer, standard library only. The code follows
[CLAUDE.md §9](../../CLAUDE.md)'s comment rules — no comments inside function bodies, one-line
docstrings — enforced by `sdk/python/lint/comments.py`, which `make lint` runs.
