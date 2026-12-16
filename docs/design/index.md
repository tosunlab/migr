# Design

These pages explain why migr is built the way it is: the decisions behind the operation IR, the
driver contract, the lock-impact model, the way a run executes and recovers, and shadow-table
migrations. They are for contributors, and for operators who want to know what a guarantee rests
on. The reference pages say what each piece does; these say why, and what breaks if it changes.

## The three properties

Every design decision here serves one of three properties. A change that weakens one is a bug,
however convenient.

| Property | What it means | Where it is defended |
|---|---|---|
| Database independence | A migration says what changes; a driver decides how, for PostgreSQL 16/17, MySQL 8.0, MariaDB 11.4 or SQLite. | [The Operation IR](./ir.md), [The driver contract](./drivers.md) |
| Language independence | Every SDK emits byte-identical IR for the same migration, so Go, TypeScript and SQL migrations are one thing to the engine. | [The Operation IR](./ir.md), [Runtime protocol](../protocol.md) |
| Safe on a live database | Bounded lock waits, per-operation lock costs read from the connected server, automatic safer rewrites, and shadow-table online DDL fed from the replication log. | [The lock-impact model](./lock-impact.md), [The run model](./runs.md), [Shadow-table internals](./shadow-tables.md) |

## How a migration travels

1. A runtime asks the migration what it does. A Go or TypeScript migration runs in its own process
   and answers over the [runtime protocol](../protocol.md); a `.sql` file is parsed in the engine.
   Either way the answer is a list of operations in the [IR](./ir.md), never SQL.
2. The planner compiles each operation through the connected [driver](./drivers.md), and asks the
   session what each one costs: whether the engine can do it, and what it locks. That
   [verdict](./lock-impact.md) is read from the server's own version, and a safer rewrite replaces
   an operation where the session has one.
3. The engine [runs](./runs.md) the plan under the migration lock, in parts that each commit with a
   history row saying how far the migration got, retrying a lock wait within a bound and recording
   enough to resume anything it could not finish.
4. A migration marked for online DDL runs through a [shadow table](./shadow-tables.md) instead:
   copied in chunks, kept current from the replication log, and swapped in under a brief lock once
   an operator confirms.

## Pages

- [The Operation IR](./ir.md): why migrations emit neutral operations with logical types, how the
  IR is versioned, how a down is derived, and how checksums decide drift.
- [The driver contract](./drivers.md): the pure driver and the pinned session, transactions as
  closures, the migration lock, read-only queries, and the optional interfaces a driver uses to say
  more than the minimum.
- [The lock-impact model](./lock-impact.md): the two verdict axes, why a verdict is an upper bound
  resolved from the server, table-dependent costs, rewrites, and how the zero-downtime suite holds
  every declaration to what it promises.
- [The run model](./runs.md): parts and dirty rows, retries, resume and resolve, derived downs
  checked against the live schema, chunked data migrations and release gates.
- [Shadow-table internals](./shadow-tables.md): the copy, the change stream, the hold, the cutover,
  and how each engine does them.

The operator-facing side of the same material is the [zero-downtime guide](../zero-downtime.md),
and the normative specifications are the [IR reference](../ir.md) and the
[runtime protocol](../protocol.md).
