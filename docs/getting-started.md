---
title: Getting started
---

# Getting started

This page installs migr, writes a first migration in SQL, and runs it against a SQLite file, so you
need no database server. Then it shows what changes for PostgreSQL or MySQL, and where to go next.

## Install

Pick one. Each installs the same binary.

```console
$ brew install tosunlab/tap/migr          # macOS or Linux, with shell completions
$ npm install --save-dev @migr/cli       # in a JavaScript project, then `npx migr`
$ docker pull ghcr.io/tosunlab/migr       # for pipelines; see the zero-downtime guide's CI job
```

Or download an archive for your platform from
[GitHub Releases](https://github.com/tosunlab/migr/releases). The
[README](../README.md#installing) shows how to verify its signature.

```console
$ migr version
```

## Start a project

```console
$ mkdir app && cd app
$ migr init
created migr.yaml
created migrations
next: `migr create add_users`, and set DATABASE_URL before `migr up`
```

`migr init` writes a `migr.yaml` for PostgreSQL. For this walkthrough, point it at a SQLite file
instead. Change the two lines under `databases.default`:

```yaml
databases:
  default:
    driver: sqlite
    dsn: ./app.db
```

`migr config` prints the whole resolved configuration, every default included, with secrets
redacted.

## Write a migration

```console
$ migr create add_users
created migrations/20261023T171330_add_users.sql
```

The file name's timestamp is the migration's version, and versions run in order. Replace the file's
template with:

```sql
-- migr:up
CREATE TABLE users (
  id    INTEGER PRIMARY KEY,
  email TEXT NOT NULL UNIQUE
);

-- migr:down
DROP TABLE users;
```

## See what will run, then run it

`migr plan` compiles every pending migration and prints what it would send, without sending anything:

```console
$ migr plan
plan — database "default", up, batch 1

this database has no migration history table yet; migr up would create it

  1  20261023T171330_add_users.sql
       1  raw  native
          CREATE TABLE users (
            id    INTEGER PRIMARY KEY,
            email TEXT NOT NULL UNIQUE
          );

1 migration, 1 operation, 1 statement. nothing was executed and nothing was recorded.
```

```console
$ migr up
up — database "default", batch 1

  1  20261023T171330_add_users.sql  1 statement  162µs

applied 1 migration in 162µs

$ migr status
status — database "default"

  applied  20261023T171330_add_users.sql  up in batch 1, 2026-10-23 17:13:36 UTC

1 migration: 1 applied
```

`migr history` shows every run, and `migr down` rolls the newest batch back:

```console
$ migr down
down — database "default", batch 2

  1  20261023T171330_add_users.sql  1 statement  204µs

rolled back 1 migration in 204µs
```

Each migration runs in one transaction where the engine allows it, and migr records it in a history
table (`migr_migrations`) in that same transaction. Once applied, a migration's file is fixed:
editing it is **checksum drift**, and `migr up` refuses (exit 4) rather than guess what you meant.

## Use your real database

Point `dsn` at it, from the environment:

```yaml
databases:
  default:
    driver: postgres          # or mysql, for MySQL and MariaDB
    dsn: ${DATABASE_URL}
```

Nothing else changes. Each driver's page lists what it supports, what each operation costs a live
database, and what it refuses: [PostgreSQL](drivers/postgres.md),
[MySQL and MariaDB](drivers/mysql.md), [SQLite](drivers/sqlite.md).

If the database already has tables that migr didn't create, start the project with `migr baseline`
instead of a first migration. It reads the live schema, writes one migration that creates it, in a
Go, TypeScript or Python project, and records that migration as applied without running it:

```
$ migr baseline
wrote migrations/20260801T090000_baseline.go
  5 operations: create_table, create_table, add_unique, add_index, add_foreign_key
recorded it as applied in default (batch 1): the database already holds it, so nothing ran
```

From then on, `migr up` runs only the migrations you add, and a fresh database built from the
migrations gets the same schema. `migr baseline` needs a project with no migrations and a database
with no migr history. It refuses a database that holds something no migration operation expresses,
such as a column type migr has no logical type for, and names each one.

## Many tenants

A database entry with a `tenants:` list is a template: migr expands it once per tenant, replacing
`{tenant}` in its `dsn`, `schema`, `replicas` and `environment`. This works for one schema per tenant
and for one database per tenant:

```yaml
databases:
  tenants:
    driver: postgres
    dsn: ${DATABASE_URL}
    schema: tenant_{tenant}       # or dsn: postgres://host/app_{tenant}
    tenants: [acme, globex, initech]
```

Quote a value that starts with `{tenant}`, as `"{tenant}"`, or YAML reads it as a mapping.

`--database tenants/acme` names one tenant, `--database tenants` names all of them, and
`--database all` names every database in `migr.yaml`. Over a group, `up`, `down`, `status`,
`history`, `plan`, `validate`, `graph`, `cutover`, `retire`, the `seed` commands and `diff --check` run
once per database, at most `--parallel` (default 4) at a time. Each database's output is printed
under its name, in order, followed by a summary:

```
$ migr up --database tenants
== tenants/acme
...
== tenants/globex
...
migr: connecting to database "tenants/globex": ...

3 databases: 2 succeeded, 1 failed
  tenants/acme     ok
  tenants/globex   failed (exit 1)
  tenants/initech  ok
```

A failure never stops or hides the others. The command exits 0 when every database succeeded. When
some failed, it exits with the code they all share (say 4, or 6), or 1 when their codes differ. With
`--json`, stdout carries one document listing each database's code, its own output and its failure.
Commands that write a file or edit one database's history (`baseline`, `squash`, `resolve`,
`seed resolve`, and `diff` without `--check`) refuse a group and ask you to name one database.

## Squash old migrations

Once a project has many migrations, `migr squash` folds the oldest into one. Every migration up to
the version you name is replaced by a single migration that builds the same schema, and the old files
are deleted:

```
$ migr squash --to 20260930T130000
wrote migrations/20260930T130001_squash.go
  4 operations: create_table, create_table, add_unique, add_index
  replaces 2 migrations, now deleted: 20260930T120000_add_people.go, 20260930T130000_add_teams.go
a database that ran all of them records the squash as applied on its next migr up; one that ran only some is refused until it runs the rest with the release before this one
```

The squash records which versions it replaces, so every database stays correct:

- A database that ran all of them treats the squash as applied. `migr status` says so, and the next
  `migr up` records it.
- A new database runs the squash, then everything after it.
- A database that ran only some of them shows the squash as `partial`. `migr up` refuses it until
  that database runs the rest with the release before the squash.

A squash rebuilds the schema only. It leaves out data operations, because a new database has no rows
for them to change. It refuses migrations whose effect migr can't read, such as `.sql` migrations and
`raw` operations. Before it keeps anything, it checks that the new migration builds exactly the
schema the old ones built. If not, it puts every file back.

You can squash again later. The new squash can fold in the earlier one, as long as every database ran
`migr up` at least once with the earlier squash in place.

## Declare the schema instead

You can also write the schema you want and let migr write the migration that gets there. Put the
declaration in `./schema`, next to `./migrations`. Use `schema.dir` in `migr.yaml` to choose another
directory. Write it in the same language as your migrations, with the same builder a migration uses:

::::tabs
:::tab Go
```go
package schema

import (
	"context"

	migr "github.com/tosunlab/migr/sdk/go"
)

func init() { migr.DeclareSchema(declare) }

func declare(ctx context.Context, s *migr.Schema) error {
	return s.CreateTable("teams").
		Column("id", migr.Int64()).
		Column("name", migr.String(64)).
		PrimaryKey("id").
		Apply(ctx)
}
```
:::
:::tab TypeScript
```ts
import { defineSchema, t } from "@migr/sdk";

export default defineSchema(async (s) => {
  await s.createTable("teams").column("id", t.int64()).column("name", t.string(64)).primaryKey("id").apply();
});
```
:::
:::tab Python
```python
from migr import t


def declare(s):
    s.create_table("teams").column("id", t.int64()).column("name", t.string(64)).primary_key("id").apply()
```
:::
::::

`migr diff --from-schema` compares the schema your migrations build with the declared one and writes
the migration that closes the gap. It doesn't open a database:

```
$ migr diff --from-schema add_teams
wrote migrations/20261216T151108_add_teams.go
  3 operations: add_column, create_table, add_index
```

The result is the same migration that `migr diff` writes from a live database holding the declared
schema. A likely rename is asked about the same way. `migr diff --from-schema --check` writes nothing
and exits 4 while the migrations don't build the declared schema yet, which suits a CI check.

A declaration states what exists: tables, columns, indexes, constraints, and views. It can't drop,
rename, or change anything, and it can't read the database. Declare everything, because whatever
the declaration leaves out, the generated migration drops.

## Choose a language

SQL is the quickest start, but a `.sql` migration is raw engine SQL. migr can't read it, so it can't
derive its down, judge its lock cost, or run it on another engine. A **Go**, **TypeScript** or
**Python** migration describes the change instead, so it runs on every driver, its down can be
derived, and every operation's cost is known before it runs.

- [Go](guides/go.md)
- [TypeScript](guides/typescript.md)
- [Python](guides/python.md)
- [SQL](guides/sql.md)

One directory can hold more than one language: each file runs in the language its extension names.
`migrations.language` only decides what `migr create` writes.

## Exit codes

Every command exits with a code a script can branch on:

| Code | Meaning |
|---|---|
| 0 | success |
| 1 | the world isn't ready: an unreachable database, a dirty run, a missing migration |
| 2 | the argument is wrong: a bad flag, a refused migration, a validation problem |
| 3 | still waiting for a lock after every retry |
| 4 | an applied migration's file changed, or `migr diff --check` found the database's schema drifted from the migrations |
| 5 | `--require-safe` found an operation above `safety.max_lock_impact` |
| 6 | a shadow-table migration is waiting for its cutover to be confirmed |

Every failure says what failed and why, then what to do about it on a line of its own:

```console
$ migr down
migr: 20261023T171330_add_users.sql: this migration declares that it cannot be undone: the rows are gone
  next: roll back only what is newer with migr down --to <its version>; only a backup taken before it ran reaches further
```

`--json` turns every command's output, and every failure, into one JSON document per stream. A
failure's document carries the same remedy as `next`.

## Next

- Gate CI on what a migration costs a live database, change a column across deploys, and run large
  changes through a shadow table: the [zero-downtime guide](zero-downtime.md).
- Draw the dependency DAG and the schema each migration builds, as text, Mermaid or Graphviz:
  [visualizing migrations](visualizing.md).
- Four complete projects, each with tests and a CI workflow to copy:
  [Go on PostgreSQL](../examples/go-postgres/README.md),
  [TypeScript on MySQL](../examples/ts-mysql/README.md),
  [all three languages on SQLite](../examples/mixed-sqlite/README.md), and a
  [zero-downtime column change](../examples/zero-downtime/README.md).
- Write an SDK of your own against the [operation IR](ir.md) and the
  [runtime protocol](protocol.md).
