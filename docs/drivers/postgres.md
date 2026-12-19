---
title: PostgreSQL
---

# PostgreSQL

`driver: postgres`, tested against PostgreSQL 16 and 17. The table below is what both declare,
since they declare the same costs. Older servers connect, and every verdict is resolved against the
version `Open` detects: PostgreSQL 10, for example, rewrote the table for an `ADD COLUMN … DEFAULT`
that 11 and later record as metadata.

```yaml
databases:
  default:
    driver: postgres
    dsn: ${DATABASE_URL}        # postgres://user:password@host:5432/db?sslmode=verify-full
    schema: public              # the one namespace migr reads and changes
```

## How a migration runs

- **One transaction per migration.** PostgreSQL's DDL is transactional, so a migration that fails
  leaves nothing behind. A lock wait that outlasts `safety.lock_timeout` rolls the whole migration
  back and reruns it after a backoff, so no lock is held while it waits.
- **The migration lock is a session advisory lock.** It dies with the session that took it, so a
  crashed run never wedges the database. A wait that times out names the session holding it.
- **A canceled statement is stopped on the server**, through PostgreSQL's cancel request, before the
  call returns. The session survives, so the run can still record what happened.
- **A migration's own reads** run in a read-only transaction, so the server refuses a write hidden
  in one. Values come back as the server's text. The placeholder is `$1`.

## Rewrites: safer forms of the same change

A session performs these operations as a sequence that blocks no write, and `migr plan` marks each
one `↳ rewritten`. Each has a switch under `safety.rewrites`, and `safety.auto_rewrite: false` turns
them all off.

| Operation | Performed as | Switch |
|---|---|---|
| `add_check`, `add_foreign_key` | `ADD … NOT VALID`, then `VALIDATE CONSTRAINT` outside any transaction | `not_valid` |
| `alter_column … NOT NULL`, no retype, 12+ | a validated `IS NOT NULL` check, then `SET NOT NULL`, then the check dropped | `not_null_check` |
| `add_index`, `drop_index` | `CREATE INDEX CONCURRENTLY`, `DROP INDEX CONCURRENTLY` | `concurrent_index` |
| `add_unique` | a concurrent unique build, then `ADD CONSTRAINT … UNIQUE USING INDEX` | `concurrent_index` |
| `add_primary_key`, 12+ | validated `IS NOT NULL` checks first, so attaching the key scans nothing | `concurrent_index` |

- **An operation on a table the same migration creates is never rewritten.** Nothing can be waiting
  on that table, and splitting the migration would only cost atomicity.
- **Each `VALIDATE` and concurrent statement runs outside any transaction.** It is bounded by
  `safety.concurrent_timeout` (unset: no bound), not the 30 s `statement_timeout`.
- **A failed concurrent build leaves an INVALID index, and the next run cleans it up.** It drops the
  leftover and retries, or rebuilds it with `REINDEX INDEX CONCURRENTLY` on a resume, and reports
  `repaired: …`. `migr status`, `migr plan` and `migr validate --connect` list any INVALID index left
  with both remedies.

## Shadow tables

A migration declaring `online: shadow_table` is performed through a copy of the table, kept current
by **logical decoding**: a replication slot and a publication of the one table, both named for the
migration and for the schema and history table it records in. So several schemas in one database,
one per tenant for example, can run the same migration at the same time, and each keeps its own
slot. The copy is swapped in by rename after you confirm it (see the
[zero-downtime guide](../zero-downtime.md#5-the-cutover)).

**The server must permit capture**, and `migr plan` names every missing prerequisite at once:
- `wal_level = logical`;
- a role with the `REPLICATION` attribute, or superuser;
- a free replication slot.

**A table is refused** before anything is created if it has:
- foreign keys, in either direction;
- dependent views or rules;
- triggers or row-level security;
- partitions or inheritance;
- a `REPLICA IDENTITY` other than `DEFAULT` or `FULL`.

**No slot outlives its migration.** The cutover's transaction drops it, and an orphan, a slot whose
migration cut over or never recorded a state, is dropped by the next `migr up`. `migr status`,
`migr cutover` and `migr plan` name every slot holding WAL, with the WAL it retains.

## Replica lag

A chunked data migration waits while any standby trails by more than
`safety.replica_lag_threshold` (5 s). PostgreSQL reports its standbys' lag on the primary
(`pg_stat_replication`), so no replica DSNs are configured; `databases.<name>.replicas` is refused
for this driver.

## Enum columns

PostgreSQL keeps an enum's labels in a type of its own (`CREATE TYPE … AS ENUM`), so migr creates
one for each `enum(…)` column, owns it on the column's behalf, and drops it with the column.

- **Its name is the table's and the column's, ending in `_enum`** (`orders_state_enum`), cut to 63
  bytes on a character boundary, with a number appended if that name is taken. The suffix keeps it
  clear of the row type a later table named `orders_state` would create. The name is never part of a
  schema: a column reads back as `enum(…)` whatever its type is called, including one your own SQL
  created.
- **A type migr did not create is never altered or dropped.** A column using one, such as a `status`
  type shared by several tables, is changed by moving it to a type migr owns.
- **Appending or inserting labels is cheap.** It is `ALTER TYPE … ADD VALUE`, which takes no lock on
  the table. PostgreSQL refuses to use a label in the transaction that added it, so a migration that
  adds a label and then writes it fails with error `55P04`: write it in the next migration.
- **Removing or reordering labels rebuilds the type** and rewrites the table through `text`. A row
  holding a removed label fails the migration rather than losing its value. So does changing an enum
  column to or from another type.
- **A rebuild is refused while a check constraint, a partial index or an expression index names the
  column**, and the error names them: drop them in the migration before and add them back after.
- **Enum changes run in place, never through a shadow table**, because the type is created, changed
  and dropped against the database with its column. A shadow-table migration refuses them.
- **A migration holding an enum change cannot be resumed between its parts**, like any step compiled
  against the database. It is refused before anything runs.
- **An array of enums, and a generated enum column,** are refused with the reason.
- **A generated column and an identity exclude each other,** as the IR requires: a column computes its
  value or numbers itself, never both.
- **A drop with no recorded `from`** cannot know the column was an enum, so it leaves the type
  behind. That is harmless, because a new type never reuses a taken name. `migr diff` always
  records `from`.

## Identity columns

A column that numbers itself — an `int16`, `int32` or `int64` carrying `identity: by_default` or
`identity: always` — compiles to PostgreSQL's native `GENERATED BY DEFAULT AS IDENTITY` or
`GENERATED ALWAYS AS IDENTITY`, keeping its `NOT NULL`. Both forms work here; `always` is
PostgreSQL's alone, and the other engines refuse it.

- **It reads back exactly.** Introspection reports `by_default` and `always` from the catalog, with
  no unrepresentable marker. The column's internal sequence is owned by it and never surfaces as a
  stand-alone one. A type change between integer types carries the sequence's own type and bounds
  across — measured on 16 and 17, `int32 → int64` widens the sequence to `bigint`, and narrowing
  carries it back.
- **Non-default sequence options are marked.** An identity created with options a plain `GENERATED …
  AS IDENTITY` would not (a `START`, `INCREMENT`, `MINVALUE`, `MAXVALUE` below the column's integer
  width, `CACHE` or `CYCLE`) reads back marked unrepresentable, naming what differs, since no
  operation carries them. A counter that has merely advanced (a high last value) is not an option and
  is not marked.
- **A legacy `serial` stays marked.** A `nextval` default over an owned sequence is a shape no
  operation creates, so a `serial` column still reads back marked unrepresentable, unchanged.
- **Adding one rewrites the table.** `add_column` with an identity gives every existing row the next
  value of a new sequence under an exclusive lock, so it is `table_rewrite` — measured on 16 and 17,
  a concurrent writer waited ~5s on a loaded table before the statement committed. `create_table`
  with an identity key stays `lock_free`.
- **A data operation leaves the counter past what it wrote.** PostgreSQL never advances an identity's
  counter for an insert that supplies the value, so a `data_copy` or `data_transform` that writes
  explicit values into a `by_default` identity column advances the sequence to the written maximum,
  and only where that leads the counter — never backwards, and never below the counter's minimum (a
  copied id of zero leaves it alone rather than failing). The advance runs in the operation's own
  transaction, and for a chunked copy after every chunk, so a paced or interrupted run never leaves
  committed ids above the counter; the maximum it reads is an index scan on an identity key and a
  table scan on an unindexed column. The next default insert gets a fresh value rather than colliding.
  (MySQL and SQLite advance their counter themselves.) Writing into an `always` identity is refused.
- **Shadow-table migrations keep numbering.** A cutover carries the original's identity sequence onto
  the shadow, so a default insert after cutover continues past the last value rather than restarting.

## Sequences

migr creates, alters and drops **stand-alone** sequences — the named counters a namespace holds
beside its tables. Column counters (a `serial` column's sequence, an identity column's internal
sequence) are owned by their column and are never reported as stand-alone sequences. An identity
column reads back as the identity it is (see above); a `serial` column is still marked
unrepresentable, since no operation creates that shape.

- **Every attribute is spelled out.** `CREATE SEQUENCE` and `ALTER SEQUENCE` state the increment,
  both bounds, the start, the cache and the cycle, each from its neutral default (increment 1, cache
  1, cycle off, and the bound a direction counts away from left open as `NO MINVALUE` / `NO
  MAXVALUE`). Nothing is left to the engine's own defaults. Every sequence is created `AS bigint`.
- **`ALTER SEQUENCE` restates the definition and never restarts it**: the value the sequence has
  reached stays where it is. If the new bounds exclude that value, PostgreSQL refuses the alter
  itself (error `22023`), so migr adds no refusal of its own — the server's error surfaces.
- **`DROP SEQUENCE` never cascades.** If a column default still draws on the sequence, PostgreSQL's
  error surfaces rather than the dependent being dropped.
- **A sequence that counts in a type narrower than `bigint`** (one your own SQL created `AS
  smallint`, say) reads back with its bounds and a marker: migr creates every sequence as `bigint`.
- **Lock impact (measured on 16 and 17):** `create_sequence` is `lock_free`; `alter_sequence` and
  `drop_sequence` are `brief_exclusive` — each takes a lock on the sequence that a concurrent
  `nextval` waits on for a metadata moment and no table is touched.

## Extensions

migr tracks extensions installed into the current schema — `CREATE EXTENSION` and `DROP EXTENSION`,
versions included. It does not alter one in place: to move between versions, migr refuses the change
and names the `ALTER EXTENSION … UPDATE` you run yourself, so a version jump is never silent.

- **A version in a migration is pinned only when stated; a version read from a server is always
  reported.** `CREATE EXTENSION "hstore" VERSION '1.4'` pins a version; `CREATE EXTENSION "pgcrypto"`
  takes the server's default. Read back, every extension states the version it is actually installed
  at — even one installed at the default. An absent version in a migration means "the server's
  default" when installing and agrees with whatever version is installed when compared, so installing
  at the default never reads back as drift and never flips when a server package moves its default.
- **An extension that would install outside the current schema fails the migration.** Some
  extensions (`adminpack`, the procedural languages) are pinned to another schema by their control
  file and install there however the create is written — where migr, which reads only the current
  schema, would never see them. The create runs a second statement in its own transaction that
  raises when the extension did not land in the current schema, rolling the create back and naming
  why. It compares schema names rather than casting one back to a type, so a mixed-case or dotted
  schema is handled. Install such an extension with raw SQL if you need it.
- **`DROP EXTENSION` is `RESTRICT`, never `CASCADE`.** If something outside the extension still
  depends on it, PostgreSQL's error surfaces rather than the dependent being dropped with it.
- **Every object an extension owns is left out of the schema.** An extension such as
  `pg_stat_statements` installs views (and sometimes tables or sequences) into the current schema;
  migr reads none of them as the operator's own, so a diff never proposes dropping them. A column
  whose type an extension provides (`citext`, `hstore`) still reads back as unrepresentable, as it
  did before.
- **Lock impact (measured on 16 and 17):** `create_extension` is `lock_free` — a create's install
  script builds only the extension's own new objects, with no pre-existing user table to lock.
  `drop_extension` is `long_exclusive`, like `drop_table`: a drop must lock every dependent before it
  can remove the extension, so `DROP EXTENSION … RESTRICT` queues an `AccessExclusiveLock` on a user
  table that holds a column of the extension's type (and on any extension-owned relation a client
  reads), behind readers and ahead of writers, until it reports the dependency or its lock wait times
  out and the engine retries.

## What the catalog can't say

An index, unique constraint or primary key with a shape no operation carries reads back with its key
and a marker. `migr diff` then never drops or rebuilds it as something it isn't: an identical one on
both sides is no change, and any other change to it is refused with the marker's reason. The shapes:

- `INCLUDE` columns: they never enter the key, so `CREATE INDEX "i" ON "t" ("a") INCLUDE ("b")`
  reads back as an index on `a`, marked with the columns it includes;
- an access method other than `btree`, a non-default operator class or collation, a descending
  column, or NULLs ordered against the default for their direction;
- `NULLS NOT DISTINCT` on a unique index.

## What it costs: capabilities and lock impact

*Declared cost* is the driver's verdict for the operation. *Cost as migr runs it* is what a session
pays after the rewrites above. The four drops that delete storage are `long_exclusive` because the
files are unlinked before the lock is released.

<!-- migr:lock-table postgres -->
| Operation | Support | Declared cost | Cost as migr runs it | Zero-downtime |
|---|---|---|---|---|
| create_table | native | `lock_free` | `lock_free` | yes |
| create_table, identity | native | `lock_free` | `lock_free` | yes |
| create_table, identity always | native | `lock_free` | `lock_free` | yes |
| drop_table | native | `long_exclusive` | `long_exclusive` | **no** |
| rename_table | native | `brief_exclusive` | `brief_exclusive` | yes |
| add_column, nullable, no default | native | `brief_exclusive` | `brief_exclusive` | yes |
| add_column, constant default | native | `brief_exclusive` | `brief_exclusive` | yes |
| add_column, default evaluated per row (uuid) | native | `table_rewrite` | `table_rewrite` | **no** |
| add_column, generated stored | native | `table_rewrite` | `table_rewrite` | **no** |
| add_column, generated virtual | unsupported | — | — | — |
| add_column, identity added | native | `table_rewrite` | `table_rewrite` | **no** |
| add_column, enum | emulated (owned enum type) | `brief_exclusive` | `brief_exclusive` | yes |
| drop_column | native | `brief_exclusive` | `brief_exclusive` | yes |
| rename_column | native | `brief_exclusive` | `brief_exclusive` | yes |
| alter_column, change type | native | `table_rewrite` | `table_rewrite` | **no** |
| alter_column, set NOT NULL | native | `long_exclusive` | `brief_exclusive`, rewritten (`safety.rewrites.not_null_check`) | yes |
| alter_column, drop NOT NULL | native | `brief_exclusive` | `brief_exclusive` | yes |
| alter_column, set default | native | `brief_exclusive` | `brief_exclusive` | yes |
| alter_column, drop default | native | `brief_exclusive` | `brief_exclusive` | yes |
| alter_column, enum append | emulated (owned enum type) | `table_rewrite`, or `brief_exclusive` where the enum type is migr's own and no column but this one uses it | `table_rewrite` | where the table allows |
| alter_column, enum remove | emulated (owned enum type) | `table_rewrite` | `table_rewrite` | **no** |
| add_index | native | `long_exclusive` | `lock_free`, rewritten (`safety.rewrites.concurrent_index`) | yes |
| add_index, partial | native | `long_exclusive` | `lock_free`, rewritten (`safety.rewrites.concurrent_index`) | yes |
| add_index, expression | native | `long_exclusive` | `lock_free`, rewritten (`safety.rewrites.concurrent_index`) | yes |
| add_index, unique partial | native | `long_exclusive` | `lock_free`, rewritten (`safety.rewrites.concurrent_index`) | yes |
| add_index, unique expression | native | `long_exclusive` | `lock_free`, rewritten (`safety.rewrites.concurrent_index`) | yes |
| drop_index | native | `long_exclusive` | `lock_free`, rewritten (`safety.rewrites.concurrent_index`) | yes |
| add_foreign_key | native | `long_exclusive`; `brief_exclusive` from a table the migration creates | `brief_exclusive`, rewritten (`safety.rewrites.not_valid`) | yes |
| drop_foreign_key | native | `brief_exclusive` | `brief_exclusive` | yes |
| add_unique | native | `long_exclusive` | `brief_exclusive`, rewritten (`safety.rewrites.concurrent_index`) | yes |
| drop_unique | native | `long_exclusive` | `long_exclusive` | **no** |
| add_check | native | `long_exclusive` | `brief_exclusive`, rewritten (`safety.rewrites.not_valid`) | yes |
| drop_check | native | `brief_exclusive` | `brief_exclusive` | yes |
| add_primary_key | native | `long_exclusive` | `brief_exclusive`, rewritten (`safety.rewrites.concurrent_index`) | yes |
| drop_primary_key | native | `long_exclusive` | `long_exclusive` | **no** |
| create_view | native | `lock_free` | `lock_free` | yes |
| create_view, or replace | native | `brief_exclusive` | `brief_exclusive` | yes |
| drop_view | native | `brief_exclusive` | `brief_exclusive` | yes |
| set_comment | native | `lock_free` | `lock_free` | yes |
| create_sequence | native | `lock_free` | `lock_free` | yes |
| create_sequence, defaults | native | `lock_free` | `lock_free` | yes |
| create_sequence, descending | native | `lock_free` | `lock_free` | yes |
| drop_sequence | native | `brief_exclusive` | `brief_exclusive` | yes |
| alter_sequence | native | `brief_exclusive` | `brief_exclusive` | yes |
| create_extension | native | `lock_free` | `lock_free` | yes |
| create_extension, default version | native | `lock_free` | `lock_free` | yes |
| drop_extension | native | `long_exclusive` | `long_exclusive` | **no** |
| raw | native | `unknown` | `unknown` | **no** |
| data_copy | native | `long_exclusive` | `long_exclusive` | **no** |
| data_backfill | native | `table_rewrite` | `table_rewrite` | **no** |
| data_transform | native | `table_rewrite` | `table_rewrite` | **no** |

Refused on this server:

- **add_column, generated virtual**: column "email_lower" is a VIRTUAL generated column, which PostgreSQL has no form of before 18: this server keeps a generated value with the row (STORED) only -- declare it stored, or compute the value in the application
<!-- /migr:lock-table -->
