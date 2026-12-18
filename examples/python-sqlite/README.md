# Python on SQLite

Three Python migrations run against a SQLite file, so there is no server to start:

| File | What it does |
|---|---|
| `20261101T090000_create_authors.py` | creates `authors`, with an authored `down` that drops it |
| `20261101T090100_create_books.py` | creates `books` and its foreign key to `authors` |
| `20261101T090200_add_books_isbn.py` | adds a unique `isbn`, declaring the books migration as a dependency |

Every file runs through the Python runtime migr starts from the project's virtual environment.
`migrations.language: python` in `migr.yaml` only decides what `migr create --lang` writes.

## Run it

You need [migr](../../README.md#installing) and Python 3.11 or later.

```console
$ python3 -m venv .venv
$ .venv/bin/pip install migr
$ migr plan
$ migr up
up — database "default", batch 1

  1  20261101T090000_create_authors.py  1 statement  154µs
  2  20261101T090100_create_books.py    7 statements  1.204ms
  3  20261101T090200_add_books_isbn.py  2 statements  289µs

applied 3 migrations in 1.648ms
$ migr down --step 3
```

migr runs `.venv/bin/python` when the project has a `.venv`, and `python3` on PATH otherwise. The
database is `./app.db`, or whatever `DATABASE_URL` names.

## What to look at

- **`migr plan` marks the foreign key `emulated: table rebuild`.** SQLite's `ALTER TABLE` cannot add
  a foreign key, so the driver copies the table into one carrying the key. That is 7 statements where
  the migration describes 2 operations, and the plan says so before anything runs.
- **The isbn migration declares `dependencies = ["20261101T090100"]`.** A dependency names a version,
  and one graph is resolved over every runtime's migrations. Here it only states what the timestamps
  already order; a dependency pointing backwards in time is where it changes the order.
- **`migr status` prints version order and says so**, because it starts no runtime, and only a
  runtime can report a dependency. `migr plan` prints the order a run uses.
- **`migr validate` warns `missing-down` twice.** The books and isbn migrations author no down, so
  migr derives one by inverting what `up` emits. The authors migration authors its own, which drops
  the table it created.
- **No migration names a native type.** `t.int64()`, `t.string(255)` and `t.string(32)` are logical
  types the SQLite driver compiles; the same migration run against PostgreSQL or MySQL would compile
  to that engine's types instead.

## Using this as a starting point

This project installs the SDK from this repository, since it is not on PyPI yet. In your own copy,
run `pip install migr` instead of installing the local `sdk/python` path. The `test/examples/run.sh`
that drives this example installs the local SDK with `pip install ../../sdk/python`, the way the
TypeScript example links its own SDK with a `file:` dependency.
