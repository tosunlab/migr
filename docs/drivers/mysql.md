---
title: MySQL and MariaDB
---

# MySQL and MariaDB

`driver: mysql` serves both, tested against **MySQL 8.0** and **MariaDB 11.4**. The driver reads which
variant it is connected to at `Open`, and a few answers differ between them, so each has a table of
its own below.

```yaml
databases:
  default:
    driver: mysql
    dsn: ${DATABASE_URL}          # user:password@tcp(host:3306)/db
    replicas: [${REPLICA_DSN}]    # optional: where replica lag is read, by host:port
```

## How a migration runs

- **DDL commits as it runs.** Neither server can roll a schema change back. A migration is therefore
  a sequence of committed statements. One that fails part way is recorded **dirty**, naming the
  statements that survived, and every later run is refused until it's settled:
  - `migr resolve --resume` carries it on from the statement that failed;
  - `--applied` or `--rolled-back` records what you did by hand.
- **A lock wait is retried from the statement that waited.** The statements before it already
  committed, and running them again would fail.
- **The migration lock is `GET_LOCK`**, a named lock that dies with its session. A crashed run frees
  it as soon as the server reaps the connection.
- **A canceled statement is stopped with `KILL QUERY`** from a second connection, before the call
  returns, so a queued `ALTER` doesn't keep waiting for its whole `lock_wait_timeout`.
- **A migration's own reads** are read-only twice over: a read-only transaction, and
  `transaction_read_only` pinned around it. DDL commits implicitly and would escape the first alone.
  The placeholder is `?`.

## Changing a column is a redefinition

MySQL has no statement that changes one attribute of a column. A type or nullability change is a
`MODIFY COLUMN`, which drops every attribute it doesn't restate. So `alter_column` is **emulated**:
the driver reads the column as it stands and restates everything else. It refuses rather than guesses
where a redefinition would silently lose something. `alter_column` that only drops a default compiles
without reading the table.

## Identity columns

A column with `identity: by_default` is an `AUTO_INCREMENT` column: the server numbers each row whose
insert gives no value, and keeps a value an insert does give. Neither MySQL nor MariaDB enforces an
`always` identity — each keeps whatever value an insert hands the column — so `identity: always` is
refused with a reason. Declare it `by_default`, or enforce it in the application. An `AUTO_INCREMENT`
column reads back as `identity: by_default`; the table-level counter is not part of the snapshot.

InnoDB numbers one `AUTO_INCREMENT` column per table and it must lead a key. So `create_table` accepts
one identity column, which must be the first column of the primary key; a second identity, or one that
does not lead the key, is refused with the server's own error 1075. `add_column` names no key in the
same statement, so it refuses an identity column outright (also 1075): create the table with the column
keyed, or add the plain column, add an index that leads it, then set `AUTO_INCREMENT` with a `raw`
operation — `migr diff` never adds an identity to an existing column, so no other operation does that step.

`alter_column` keeps the counter across a change between integer types — the redefinition restates
`AUTO_INCREMENT`, so the table's next value survives the rewrite (`int` to `bigint` is a `COPY`,
`table_rewrite`, measured on both servers). A change to a non-integer type, one making the column
nullable, or one giving it a default is refused, since none of those can carry the counter.

`drop_primary_key` runs directly. MySQL refuses (error 1075) to drop the key that leads an
`AUTO_INCREMENT` column with no other index to lead it — whether a key does is a fact of the table
that only the server settles — so the driver surfaces that failure with the column's name and what to
do (add an index leading the column, as a `raw` operation in an earlier migration, or drop the counter
first). A key the counter does not depend on is dropped as before.

A migration performed through a shadow table carries the table's `AUTO_INCREMENT` value to the shadow
before cutover, so no id is handed out twice.

A `float`, `double` or `decimal` column MySQL also numbers has no identity the IR can carry (an
identity numbers an `int16`, `int32` or `int64`), so it reads back marked unrepresentable rather than
as an identity `migr diff` could not rebuild.

## Costs that depend on the table

Which algorithm a server picks can depend on the table itself. A `COMPRESSED` or `FULLTEXT`-indexed
table is rebuilt for an `add_column` or `drop_column` that is otherwise instant, and so is a MySQL
table at 64 instant row versions. Those operations are declared at their worst, `table_rewrite`, and
`migr plan` reads the first queued migration's table to confirm the cheaper cost, marked
*(read from the table)*. Without the `PROCESS` grant, MySQL 8.0.29 and later can't report row versions,
so the cost stays at its worst. migr never asks for that grant.

## Shadow tables

A migration declaring `online: shadow_table` is performed through a copy of the table, kept current
by reading the server's **binary log** in row format, and swapped in by rename after you confirm it
(see the [zero-downtime guide](../zero-downtime.md#5-the-cutover)). The log position is recorded:
- as a GTID set where the server records GTIDs, and as a file and offset where it doesn't;
- on MariaDB, as its own `domain-server-sequence` GTID.

**The server must permit capture**, and `migr plan` names every missing prerequisite at once:
- `log_bin` on, `binlog_format = ROW`, `binlog_row_image = FULL`;
- the grants `REPLICATION SLAVE` and `REPLICATION CLIENT`. On MariaDB these are `BINLOG MONITOR`, plus
  `REPLICATION MASTER ADMIN`;
- MySQL 8.0.13 or later, or MariaDB 11.4 or later.

A stopped run reads on from its recorded position, as long as the server still keeps the log there.
`migr plan` prints `binlog_expire_logs_seconds`, because neither server holds the log for a reader
that isn't connected.

**A table is refused** if it has:
- foreign keys, in either direction;
- triggers;
- a column type the replay can't render;
- on MySQL, checks with names you gave them;
- on MariaDB, system versioning.

**These operations are refused through a shadow table:** `add_unique`, `rename_column`, `drop_check`,
and both foreign-key operations.

## Replica lag

A chunked data migration waits while any replica named in `databases.<name>.replicas` trails by more
than `safety.replica_lag_threshold` (5 s), read with `SHOW REPLICA STATUS`. A replica that can't be
read holds the migration too, rather than letting it run unpaced.

## What the catalog can't say

- **`timestamp` and `timestamptz`** are both stored as `datetime(6)`, so a column read back is a guess
  between them. `migr diff` refuses to act on a guess.
- **MariaDB's `json`** is a `longtext` with a `json_valid` check, which is how it is told apart from `text`.
- **On MariaDB, `RESTRICT` reads back as `no_action`**: the server reports `RESTRICT` for a clause
  that was never written.

## Sequences

Stand-alone sequences are MariaDB's; MySQL has none, so `create_sequence`, `alter_sequence` and
`drop_sequence` are refused there with a reason (an `AUTO_INCREMENT` column or a one-row counter
table is the MySQL way). The verdict follows the server flavour read at `Open`. Because `create_sequence`
and `alter_sequence` spell their definition against the session they resolve to `emulated`; a
`drop_sequence` names only the sequence and compiles directly, so it is `native` on MariaDB.

On MariaDB:

- **Every attribute is spelled explicitly.** A bare `CREATE SEQUENCE` on MariaDB caches 1000 and
  leaves `MAXVALUE` at the engine's own; the neutral defaults are increment 1, cache 1, ascending min
  1 and max `9223372036854775806`, descending min `-9223372036854775807` and max -1. A definition
  left to the engine would not read back equal to the same sequence on another engine, so the driver
  writes `START WITH ... INCREMENT BY ... MINVALUE ... MAXVALUE ... CACHE ... NOCYCLE` in full.
- **`alter_sequence` restates the whole definition and never `RESTART`s.** `ALTER SEQUENCE ... START
  WITH` sets the start a later `RESTART` would use and does not move the value the sequence has
  reached: measured, a sequence drawn to 4 and then altered to `START WITH 500` hands out 4 next. If
  an alter's new bounds exclude the value already reached, the alter succeeds and the next `NEXTVAL`
  fails with error 4084 ("Sequence has run out") — the engine's own honest signal.
- **`drop_sequence` does not cascade, and MariaDB does not refuse it.** A column default drawing from
  the sequence is left dangling: the drop succeeds silently, and the next insert that would draw from
  it fails with error 1146 (`Table ... doesn't exist`), measured on 11.4.
- **Definitions MariaDB cannot hold are refused, not left to fail midway** (DDL there is not
  transactional). Measured on 11.4: any attribute at int64's floor (`-9223372036854775808`) is a 1064
  parse error; a maximum at int64's ceiling (`9223372036854775807`, which only a descending maximum
  reaches, since an ascending one folds to absent) and a cache and increment whose reserved batch
  overflows int64 (the server holds it only while `cache < (int64's ceiling - |increment|) /
  |increment|`) are 4085. A bound stated at MariaDB's *own* extreme (`9223372036854775806` ascending
  max, `-9223372036854775807` descending min) is refused too: the server reports its own extreme as
  no bound at all, so a stated one never reads back — leave it out and the driver spells it for an
  unbounded sequence.
- **Introspection** reads each `TABLE_TYPE='SEQUENCE'` object's attributes from the sequence itself.
  A sequence never appears among the tables. An ascending sequence at the engine's highest reads back
  with no max, a descending one at the lowest with no min, so the bare and descending definitions read
  back equal to what was written. A `NOCACHE` sequence (cache 0) and a zero-increment one (which draws
  with `auto_increment_increment` at run time) are marked unrepresentable, the operation set spelling
  neither a cache below one nor a step of zero.

## What it costs: capabilities and lock impact

### MySQL 8.0

As compose runs it, with the binary log on.

<!-- migr:lock-table mysql 8.0 -->
| Operation | Support | Declared cost | Cost as migr runs it | Zero-downtime |
|---|---|---|---|---|
| create_table | native | `lock_free` | `lock_free` | yes |
| create_table, identity | native | `lock_free` | `lock_free` | yes |
| create_table, identity always | unsupported | — | — | — |
| drop_table | native | `long_exclusive` | `long_exclusive` | **no** |
| rename_table | native | `brief_exclusive` | `brief_exclusive` | yes |
| add_column, nullable, no default | native | `table_rewrite`, or `brief_exclusive` where the table is not ROW_FORMAT=COMPRESSED and carries no FULLTEXT index, and has fewer than 64 instant row versions -- which only a session holding PROCESS can read, so without it this stays a rewrite | `table_rewrite` | where the table allows |
| add_column, constant default | native | `table_rewrite`, or `brief_exclusive` where the table is not ROW_FORMAT=COMPRESSED and carries no FULLTEXT index, and has fewer than 64 instant row versions -- which only a session holding PROCESS can read, so without it this stays a rewrite | `table_rewrite` | where the table allows |
| add_column, default evaluated per row (uuid) | unsupported | — | — | — |
| add_column, generated stored | native | `table_rewrite` | `table_rewrite` | **no** |
| add_column, generated virtual | native | `table_rewrite`, or `brief_exclusive` where the table is not ROW_FORMAT=COMPRESSED and carries no FULLTEXT index, and has fewer than 64 instant row versions -- which only a session holding PROCESS can read, so without it this stays a rewrite | `table_rewrite` | where the table allows |
| add_column, identity added | unsupported | — | — | — |
| add_column, enum | native | `table_rewrite`, or `brief_exclusive` where the table is not ROW_FORMAT=COMPRESSED and carries no FULLTEXT index, and has fewer than 64 instant row versions -- which only a session holding PROCESS can read, so without it this stays a rewrite | `table_rewrite` | where the table allows |
| drop_column | native | `table_rewrite`, or `brief_exclusive` where the table is not ROW_FORMAT=COMPRESSED and carries no FULLTEXT index, and has fewer than 64 instant row versions -- which only a session holding PROCESS can read, so without it this stays a rewrite, and the column is in no index | `table_rewrite` | where the table allows |
| rename_column | native | `brief_exclusive` | `brief_exclusive` | yes |
| alter_column, change type | emulated (column redefinition) | `table_rewrite` | `table_rewrite` | **no** |
| alter_column, set NOT NULL | emulated (column redefinition) | `table_rewrite` | `table_rewrite` | **no** |
| alter_column, drop NOT NULL | emulated (column redefinition) | `table_rewrite` | `table_rewrite` | **no** |
| alter_column, set default | emulated (column redefinition) | `brief_exclusive` | `brief_exclusive` | yes |
| alter_column, drop default | native | `brief_exclusive` | `brief_exclusive` | yes |
| alter_column, enum append | emulated (column redefinition) | `table_rewrite` | `table_rewrite` | **no** |
| alter_column, enum remove | emulated (column redefinition) | `table_rewrite` | `table_rewrite` | **no** |
| add_index | native | `long_exclusive` | `long_exclusive` | **no** |
| add_index, partial | unsupported | — | — | — |
| add_index, expression | emulated (functional index) | `long_exclusive` | `long_exclusive` | **no** |
| add_index, unique partial | unsupported | — | — | — |
| add_index, unique expression | emulated (functional index) | `long_exclusive` | `long_exclusive` | **no** |
| drop_index | native | `brief_exclusive` | `brief_exclusive` | yes |
| add_foreign_key | native | `table_rewrite`; `brief_exclusive` from a table the migration creates | `table_rewrite` | from a table the migration creates |
| drop_foreign_key | native | `brief_exclusive` | `brief_exclusive` | yes |
| add_unique | native | `long_exclusive` | `long_exclusive` | **no** |
| drop_unique | native | `brief_exclusive` | `brief_exclusive` | yes |
| add_check | native | `table_rewrite` | `table_rewrite` | **no** |
| drop_check | native | `brief_exclusive` | `brief_exclusive` | yes |
| add_primary_key | native | `table_rewrite` | `table_rewrite` | **no** |
| drop_primary_key | native | `table_rewrite` | `table_rewrite` | **no** |
| create_view | native | `lock_free` | `lock_free` | yes |
| create_view, or replace | native | `brief_exclusive` | `brief_exclusive` | yes |
| drop_view | native | `brief_exclusive` | `brief_exclusive` | yes |
| set_comment | emulated (column redefinition) | `brief_exclusive` | `brief_exclusive` | yes |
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

- **create_table, identity always**: identity column "id" is declared ALWAYS, which refuses an insert that gives its own value -- a promise only PostgreSQL enforces. MySQL and MariaDB keep whatever value an insert hands an AUTO_INCREMENT column and have nothing that refuses one, so ALWAYS here would be a guarantee this engine does not make. Declare it BY DEFAULT, or enforce it in the application
- **add_column, default evaluated per row (uuid)**: column "nickname" is added with a uuid default, which MySQL writes into every existing row and therefore refuses outright with error 1674 while it writes a binary log: the value would differ on a replica. This server has log_bin on. A new table may declare the same default, and so may a later alter_column, so adding the column without one and setting it afterwards is two operations that do work -- or generate the value in the application
- **add_column, identity added**: column "number" is added as an identity, which MySQL spells AUTO_INCREMENT and refuses (error 1075) unless the column is defined as a key in the same statement -- and ADD COLUMN names no key. Create the table with the identity column leading its primary key, or add the plain column, add an index that leads it, then set AUTO_INCREMENT with a raw operation: migr diff will not add an identity to an existing column, so no non-raw operation does that step
- **add_index, partial**: a partial index covers only the rows a WHERE predicate matches, which PostgreSQL and SQLite have and neither MySQL nor MariaDB does: there is no spelling of it that would not silently index every row instead. Filter in the application, or key a separate table that holds only the rows wanted
- **add_index, unique partial**: a partial index covers only the rows a WHERE predicate matches, which PostgreSQL and SQLite have and neither MySQL nor MariaDB does: there is no spelling of it that would not silently index every row instead. Filter in the application, or key a separate table that holds only the rows wanted
- **create_sequence**: MySQL has no stand-alone sequence: AUTO_INCREMENT counts one column of one table and there is no CREATE SEQUENCE. MariaDB 11.4 has them and this server is MySQL. Use an AUTO_INCREMENT column, or a one-row table whose value a migration advances
- **create_sequence, defaults**: MySQL has no stand-alone sequence: AUTO_INCREMENT counts one column of one table and there is no CREATE SEQUENCE. MariaDB 11.4 has them and this server is MySQL. Use an AUTO_INCREMENT column, or a one-row table whose value a migration advances
- **create_sequence, descending**: MySQL has no stand-alone sequence: AUTO_INCREMENT counts one column of one table and there is no CREATE SEQUENCE. MariaDB 11.4 has them and this server is MySQL. Use an AUTO_INCREMENT column, or a one-row table whose value a migration advances
- **drop_sequence**: MySQL has no stand-alone sequence: AUTO_INCREMENT counts one column of one table and there is no CREATE SEQUENCE. MariaDB 11.4 has them and this server is MySQL. Use an AUTO_INCREMENT column, or a one-row table whose value a migration advances
- **alter_sequence**: MySQL has no stand-alone sequence: AUTO_INCREMENT counts one column of one table and there is no CREATE SEQUENCE. MariaDB 11.4 has them and this server is MySQL. Use an AUTO_INCREMENT column, or a one-row table whose value a migration advances
- **create_extension**: MySQL and MariaDB have no extension a schema installs: what they load is a server plugin (INSTALL PLUGIN, or plugin-load in the server's configuration), which belongs to the whole server rather than to a database and needs privileges a migration should not hold. Install it with the server's configuration
- **create_extension, default version**: MySQL and MariaDB have no extension a schema installs: what they load is a server plugin (INSTALL PLUGIN, or plugin-load in the server's configuration), which belongs to the whole server rather than to a database and needs privileges a migration should not hold. Install it with the server's configuration
- **drop_extension**: MySQL and MariaDB have no extension a schema installs: what they load is a server plugin (INSTALL PLUGIN, or plugin-load in the server's configuration), which belongs to the whole server rather than to a database and needs privileges a migration should not hold. Install it with the server's configuration
<!-- /migr:lock-table -->

### MariaDB 11.4

As compose runs it, with the binary log off.

<!-- migr:lock-table mariadb 11.4 -->
| Operation | Support | Declared cost | Cost as migr runs it | Zero-downtime |
|---|---|---|---|---|
| create_table | native | `lock_free` | `lock_free` | yes |
| create_table, identity | native | `lock_free` | `lock_free` | yes |
| create_table, identity always | unsupported | — | — | — |
| drop_table | native | `long_exclusive` | `long_exclusive` | **no** |
| rename_table | native | `brief_exclusive` | `brief_exclusive` | yes |
| add_column, nullable, no default | native | `table_rewrite`, or `brief_exclusive` where the table is not ROW_FORMAT=COMPRESSED and carries no FULLTEXT index | `table_rewrite` | where the table allows |
| add_column, constant default | native | `table_rewrite`, or `brief_exclusive` where the table is not ROW_FORMAT=COMPRESSED and carries no FULLTEXT index | `table_rewrite` | where the table allows |
| add_column, default evaluated per row (uuid) | native | `table_rewrite` | `table_rewrite` | **no** |
| add_column, generated stored | native | `table_rewrite` | `table_rewrite` | **no** |
| add_column, generated virtual | native | `table_rewrite`, or `brief_exclusive` where the table is not ROW_FORMAT=COMPRESSED and carries no FULLTEXT index, and is not partitioned -- MariaDB rebuilds every partition for a generated column | `table_rewrite` | where the table allows |
| add_column, identity added | unsupported | — | — | — |
| add_column, enum | native | `table_rewrite`, or `brief_exclusive` where the table is not ROW_FORMAT=COMPRESSED and carries no FULLTEXT index | `table_rewrite` | where the table allows |
| drop_column | native | `table_rewrite`, or `brief_exclusive` where the table is not ROW_FORMAT=COMPRESSED and carries no FULLTEXT index | `table_rewrite` | where the table allows |
| rename_column | native | `brief_exclusive` | `brief_exclusive` | yes |
| alter_column, change type | emulated (column redefinition) | `table_rewrite` | `table_rewrite` | **no** |
| alter_column, set NOT NULL | emulated (column redefinition) | `table_rewrite` | `table_rewrite` | **no** |
| alter_column, drop NOT NULL | emulated (column redefinition) | `table_rewrite` | `table_rewrite` | **no** |
| alter_column, set default | emulated (column redefinition) | `brief_exclusive` | `brief_exclusive` | yes |
| alter_column, drop default | native | `brief_exclusive` | `brief_exclusive` | yes |
| alter_column, enum append | emulated (column redefinition) | `table_rewrite` | `table_rewrite` | **no** |
| alter_column, enum remove | emulated (column redefinition) | `table_rewrite` | `table_rewrite` | **no** |
| add_index | native | `long_exclusive` | `long_exclusive` | **no** |
| add_index, partial | unsupported | — | — | — |
| add_index, expression | unsupported | — | — | — |
| add_index, unique partial | unsupported | — | — | — |
| add_index, unique expression | unsupported | — | — | — |
| drop_index | native | `brief_exclusive` | `brief_exclusive` | yes |
| add_foreign_key | native | `table_rewrite`; `brief_exclusive` from a table the migration creates | `table_rewrite` | from a table the migration creates |
| drop_foreign_key | native | `brief_exclusive` | `brief_exclusive` | yes |
| add_unique | native | `long_exclusive` | `long_exclusive` | **no** |
| drop_unique | native | `brief_exclusive` | `brief_exclusive` | yes |
| add_check | native | `table_rewrite` | `table_rewrite` | **no** |
| drop_check | native | `brief_exclusive` | `brief_exclusive` | yes |
| add_primary_key | native | `table_rewrite` | `table_rewrite` | **no** |
| drop_primary_key | native | `table_rewrite` | `table_rewrite` | **no** |
| create_view | native | `lock_free` | `lock_free` | yes |
| create_view, or replace | native | `brief_exclusive` | `brief_exclusive` | yes |
| drop_view | native | `brief_exclusive` | `brief_exclusive` | yes |
| set_comment | emulated (column redefinition) | `brief_exclusive` | `brief_exclusive` | yes |
| create_sequence | emulated (MariaDB sequence) | `lock_free` | `lock_free` | yes |
| create_sequence, defaults | emulated (MariaDB sequence) | `lock_free` | `lock_free` | yes |
| create_sequence, descending | emulated (MariaDB sequence) | `lock_free` | `lock_free` | yes |
| drop_sequence | native | `brief_exclusive` | `brief_exclusive` | yes |
| alter_sequence | emulated (MariaDB sequence) | `brief_exclusive` | `brief_exclusive` | yes |
| create_extension | unsupported | — | — | — |
| create_extension, default version | unsupported | — | — | — |
| drop_extension | unsupported | — | — | — |
| raw | native | `unknown` | `unknown` | **no** |
| data_copy | native | `long_exclusive` | `long_exclusive` | **no** |
| data_backfill | native | `table_rewrite` | `table_rewrite` | **no** |
| data_transform | native | `table_rewrite` | `table_rewrite` | **no** |

Refused on this server:

- **create_table, identity always**: identity column "id" is declared ALWAYS, which refuses an insert that gives its own value -- a promise only PostgreSQL enforces. MySQL and MariaDB keep whatever value an insert hands an AUTO_INCREMENT column and have nothing that refuses one, so ALWAYS here would be a guarantee this engine does not make. Declare it BY DEFAULT, or enforce it in the application
- **add_column, identity added**: column "number" is added as an identity, which MySQL spells AUTO_INCREMENT and refuses (error 1075) unless the column is defined as a key in the same statement -- and ADD COLUMN names no key. Create the table with the identity column leading its primary key, or add the plain column, add an index that leads it, then set AUTO_INCREMENT with a raw operation: migr diff will not add an identity to an existing column, so no non-raw operation does that step
- **add_index, partial**: a partial index covers only the rows a WHERE predicate matches, which PostgreSQL and SQLite have and neither MySQL nor MariaDB does: there is no spelling of it that would not silently index every row instead. Filter in the application, or key a separate table that holds only the rows wanted
- **add_index, expression**: index "idx_users_id_email" keys on an expression, which MySQL builds as a functional key part and MariaDB has no form of: it indexes an expression only through a generated column, a different shape the operation set has no field for
- **add_index, unique partial**: a partial index covers only the rows a WHERE predicate matches, which PostgreSQL and SQLite have and neither MySQL nor MariaDB does: there is no spelling of it that would not silently index every row instead. Filter in the application, or key a separate table that holds only the rows wanted
- **add_index, unique expression**: index "uq_users_email_lower" keys on an expression, which MySQL builds as a functional key part and MariaDB has no form of: it indexes an expression only through a generated column, a different shape the operation set has no field for
- **create_extension**: MySQL and MariaDB have no extension a schema installs: what they load is a server plugin (INSTALL PLUGIN, or plugin-load in the server's configuration), which belongs to the whole server rather than to a database and needs privileges a migration should not hold. Install it with the server's configuration
- **create_extension, default version**: MySQL and MariaDB have no extension a schema installs: what they load is a server plugin (INSTALL PLUGIN, or plugin-load in the server's configuration), which belongs to the whole server rather than to a database and needs privileges a migration should not hold. Install it with the server's configuration
- **drop_extension**: MySQL and MariaDB have no extension a schema installs: what they load is a server plugin (INSTALL PLUGIN, or plugin-load in the server's configuration), which belongs to the whole server rather than to a database and needs privileges a migration should not hold. Install it with the server's configuration
<!-- /migr:lock-table -->
