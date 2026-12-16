# Shadow-table internals

This page explains how migr changes a large table without a long exclusive lock: it builds an
empty copy with the change already applied, keeps that copy current from the server's own
replication log, and swaps it in under a brief lock once an operator confirms. It covers why the
feed is the replication log and never a trigger, what each recorded stage means, how the copy and
the captured changes commute, and how a killed run resumes. The operator-facing guide to the same
feature is the [zero-downtime guide, section 4](../zero-downtime.md#_4-shadow-table-migrations); this
page is the reasoning under it.

## Why the replication log, not triggers

The copy is fed from the engine's own replication log — PostgreSQL logical decoding, the MySQL or
MariaDB binary log — and never from a trigger that mirrors writes into the copy.

A trigger runs inside the writing transaction. It would add synchronous work to every production
write for the whole life of the migration, which is exactly the cost a zero-downtime path exists to
avoid, and it would make the copy's correctness depend on the trigger firing for every write path,
including replicated and bulk ones. The replication log already records every committed change, out
of band, with a durable position for each. Reading it puts no work on the writer: a copy that falls
behind costs the migration time, not production latency ([internal/capture/doc.go](../../internal/capture/doc.go)).

The price is that the feature is only as available as the engine's log. SQLite has none and refuses
a shadow table outright; PostgreSQL and MySQL/MariaDB each demand server settings before migr will
start. Those costs are stated up front rather than worked around.

## The change-stream contract

The stream a shadow table reads lives behind one small interface,
[`capture.Stream`](../../internal/capture/capture.go), and the `internal/capture` package holds the
types it speaks. The package exists so it can never import `internal/driver`: the driver imports
`capture`, so the compiler refuses the reverse cycle — the same one-way rule `internal/history`
follows.

The stream is on `driver.Driver`, not on `driver.Conn`, because a `Conn` is one pinned session held
for a session-scoped lock, while a replication stream is a second connection of a different kind
with a lifetime of its own.

Three contract choices carry the design:

- **A position is a value.** `capture.Position` is opaque text in the driver's own spelling — a GTID
  set or a file and offset on MySQL, an LSN on PostgreSQL — and the engine only stores it and hands
  it back. Resuming is reading from a recorded value, not reconstructing where a copy got to, which
  is what makes every stage resumable across a process restart.
- **Close keeps, Drop releases.** The two ways to stop a stream are the two outcomes a migration can
  have. `Close` detaches and keeps the server-side resource, so the next run reads on from the
  recorded position; `Drop` releases it, and is what an abort and a finished cutover call. A resource
  left behind is an outage, not litter — an abandoned PostgreSQL slot retains WAL until the disk
  fills — so `Request.Name` is derived from the migration rather than chosen by the server, and an
  abort can find it even when a crash came before anything recorded it. `Drop` of a resource that is
  already gone is nothing, so an abort can always be run again.
- **An empty batch means the end of the log.** `Stream.Next` returns no change only once it has read
  to where the log ended as the call began. That is what lets a cutover's catch-up under its brief
  lock be complete rather than merely quick: the writes are stopped, so that end is the last write.

A `Change` carries every column as the text the server reported, nil for NULL, exactly as a
migration's own read does, so a value crossing from the log to the copy is never reinterpreted on
the way. An insert and an update carry the whole row after the write, which is what lets the copy
apply either as an upsert in any order.

## The stages, and why the stream opens first

A shadow-table migration runs through [internal/engine/shadow.go](../../internal/engine/shadow.go),
[shadow_run.go](../../internal/engine/shadow_run.go) and
[shadow_settle.go](../../internal/engine/shadow_settle.go) rather than as ordinary statements. Its
progress is recorded in a `<history table>_shadows` row. The stages are:

| Stage | What it is |
|---|---|
| `copying` | The copy is being filled from the table in chunks, while its changes are captured. |
| `syncing` | The copy is filled and held current from the log, waiting for a cutover confirmation. |
| `cut_over` | The copy has been swapped in for the table; the original is retained under a derived name. |

The start creates the empty, changed copy and writes its state row together with the dirty history
row that marks the run, in one transaction where DDL allows. Each later stage is recorded **in the
transaction of the work it reports**, so a run that stops anywhere leaves exactly what committed and
nothing half-recorded.

**The stream opens before the copy reads a row.** The start records the stream's opening position,
and only then does the copy begin. Any write the copy misses is therefore in the log *after* that
position, so replaying from it cannot leave a gap. Opening the stream after starting the copy would
leave a window of writes that neither the copy nor the log covers.

`copying` interleaves one chunk of the copy with one read of the log. `syncing` is the same read
with nothing left to copy, and it has no end of its own: it is a state held until a confirmation is
read. This is why `safety.migration_timeout` bounds the copy and never the hold.

## Why the copy and the replay commute

The copy is an **insert-ignore by key**, and every captured change is an **upsert or delete by key**.
That pairing is what makes any interleaving of the two correct, and a replay from the recorded
position harmless.

Order does not matter because each operation is keyed and idempotent:

- A captured insert or update carries the whole row after the write, so replaying it is an upsert on
  the key: applied twice, or against a row the copy already holds, it converges to the same row.
- A captured delete removes the row by key: applied against an absent row, it does nothing.
- The copy's insert-ignore writes a row only if the key is not already present, so it never clobbers
  a newer value the replay already wrote for that key.

So whether the copy reads a row before or after the log carries a change to it, the copy ends in the
same state, and re-reading the log from the last recorded position after a restart only re-applies
upserts and deletes that are already idempotent. On MySQL the chunk is
`INSERT … SELECT … FOR SHARE ON DUPLICATE KEY UPDATE k = k`, which keeps a replayed row and, unlike
`INSERT IGNORE`, does not silently swallow every other error; the replay is `REPLACE` and `DELETE`
by key. PostgreSQL uses a `FOR SHARE` copy and an idempotent upsert/delete replay. See
[the MySQL](../drivers/mysql.md) and [PostgreSQL](../drivers/postgres.md) driver pages.

## Positions and acknowledgement

The copy's progress and the log's position live in the same state row: `Cursor` is the key of the
last row the copy covered, and `Position` is the log position every applied change sits before
([internal/history/shadow.go](../../internal/history/shadow.go)). A batch is written to the copy and
its new position recorded **inside one transaction**, so the copy and the record of where the log
stands move together or not at all.

The stream is acknowledged — told it may let its log go — only after that transaction commits, and
never inside one. A PostgreSQL slot advanced inside a transaction that then rolls back stays
advanced, and would forget the very changes that transaction undid. So the order is fixed: apply and
record the position in a transaction, commit, then acknowledge. This is also why a `Next` that
failed is never read again: on MySQL the reader moves its position at each commit it reads, so a
failed read may already have consumed whole transactions. The engine closes that stream and opens
another at the last position it recorded, which is always a transaction boundary, so the next
attempt reads every following transaction whole.

## Holding until a cutover is confirmed

Once the copy has caught up, the run **holds** at `syncing` and waits. The rename at cutover is the
one irreversible moment, so it happens when a person says so.

- The hold reads the log, applies what it finds with its position, and reads a confirmation flag
  **the engine itself never writes** — only `migr cutover --confirm` sets it. A read that found
  nothing new, or whose lag is within `safety.cutover_lag`, is a point the hold could cut over from.
- Ctrl-C or SIGTERM **detaches**: it keeps the copy and its capture, records the stage, and exits
  **6**. `migr status` then shows the migration as `waiting`.
- `migr up --unattended` (or `MIGR_UNATTENDED=1`) confirms nothing and cuts over at the first read
  that is caught up — nothing new, or a lag of at most `safety.cutover_lag`. `cutover_lag` must be
  shorter than `lock_timeout`, because the catch-up under the cutover's lock has to fit in that
  bound.

The hold records its lag at least every `ShadowHeartbeat` (5 s), so a reader can tell a held copy
from an abandoned one: a reading older than that is reported as *no run is holding it*. The exact
exit codes and operator commands are in the
[zero-downtime guide, section 5](../zero-downtime.md#_5-the-cutover).

## The cutover

The cutover runs in one burst under the driver's brief lock:

1. **Catch up.** With writes stopped by the lock, the engine applies every change the log still
   holds up to now — the stream's empty batch marks that end — inside the cutover's own transaction.
2. **Swap.** The copy is renamed into the table's place and the original is renamed aside to its
   retired name. PostgreSQL does the catch-up and swap in one transaction that also swaps the index
   names. MySQL takes `LOCK TABLES`, catches up bounded by `safety.lock_timeout`, carries
   `AUTO_INCREMENT` over, and `RENAME TABLE`s both; MariaDB cannot rename under `LOCK TABLES`, so it
   uses a separate lock-holder/renamer handshake ([internal/driver/mysql/doc.go](../../internal/driver/mysql/doc.go)).
3. **Record.** The `cut_over` stage and the `applied` history row are written in the same
   transaction.

Two failure cases are handled explicitly. If the swap committed but the record did not, the next run
sees the live schema already swapped in (the copy gone, the original retired) and finishes recording.
If the cutover's own transaction **rolled back**, its catch-up writes were undone while the stream
had already read past them, so the job is reset to what the store recorded and the stream is reopened
from that position — a reread — rather than trusting a copy whose tail was lost.

After a cutover the original survives under its retired name, so a mistake is recoverable by hand.
`migr retire` (`engine.Retire`) drops that retained original under the migration lock, and refuses
a migration whose original has not been swapped out (`ErrNotCutOver`). An abort instead, with
`migr resolve --rolled-back`, releases the stream and drops the copy before appending its history
row, both by the names the state row recorded, so nothing is left holding WAL or disk.

Orphaned captures are also cleaned on the ordinary path: every `migr up`, under the migration lock
and before anything runs, asks the session's `driver.CaptureKeeper` which change-stream resources are
this project's own — a cut-over state's, or one named for a version this project carries with no
state — and drops them, reporting each through `Result.Released`. A resource in use, or one belonging
to another project, is left.

## Per-engine differences, and what is refused up front

A shadow-table migration is refused **before anything is created** when the run was not given a
`driver.Shadower`, when the server does not permit capture, or when an operation is not a change to
one existing keyed table. After the table's key is read and before the stream opens, the session's
`Shadower.Admits` is asked whether it can carry that specific table, so a table the engine cannot
carry is refused with nothing created. The precise refusal matrices — server settings, table shapes,
and which operations a shadow carries — are in the
[zero-downtime guide, section 4](../zero-downtime.md#_4-shadow-table-migrations).

| Engine | Feed | Resource it keeps | Notable refusals |
|---|---|---|---|
| PostgreSQL | pgoutput through a logical replication slot, parsed with pglogrepl | A replication slot and publication, retaining WAL until the migration finishes | `wal_level` not `logical`, no `REPLICATION`, no free slot; foreign keys either way, dependent views/rules, triggers, RLS, partitioned/inherited tables, `REPLICA IDENTITY` other than `DEFAULT`/`FULL` |
| MySQL 8.0 | Row events from the binary log via go-mysql | Nothing for a reader; retention is `binlog_expire_logs_seconds` | Before 8.0.13, `log_bin` off, `binlog_format` not `ROW`, `binlog_row_image` not `FULL`, `binlog_row_value_options` non-empty; foreign keys, triggers, user-named checks, unrenderable types |
| MariaDB 11.4 | Binary log in go-mysql's MariaDB flavor | Nothing for a reader; retention is `binlog_expire_logs_seconds` | Before 11.4; plus system-versioned tables; a user-named check is fine (its `LIKE` keeps the name) |
| SQLite | None | None | Always refused: SQLite has no replication log, so `Capture` returns `capture.ErrUnsupported` for good |

Two engine-specific hazards matter to a reader of the code. On PostgreSQL the stream matches a delete
or a key-moving update by the table's primary key read from the catalog, not by the columns pgoutput
flags; under `REPLICA IDENTITY FULL` a NULL in the old-row image stops the stream for good. On MySQL
and MariaDB a two-phase XA transaction that writes the table stops the stream, because the rows are
logged at `XA PREPARE` but the commit-or-rollback decision is logged later as a separate event the
stream does not follow. Either engine stops the stream, naming the statement, when the table's own
definition changes under it (`ALTER`, `RENAME`, `DROP`, `TRUNCATE`, index changes), because the copy
follows the table's rows, not its definition.

## Crash safety and resume

Because every stage is recorded in the transaction of its own work, a killed run leaves exactly what
had committed: the copy as far as `Cursor`, the log position as far as `Position`, and the stage the
run had reached. The capture resource is kept (the stream was `Close`d, not `Drop`ped), since
`Request.Name` is derived from the migration, the next run can find it.

`migr up` carries a stopped shadow migration on from the recorded stage and position: it reopens the
stream at `Position` and continues `copying`, `syncing` or `cut_over` from there. Resume belongs to
`migr up` alone — `migr resolve --resume` is refused for a shadow migration — and asserting a shadow
migration `applied` is refused, because only a cutover applies one. If the run died while `syncing`
but the live schema shows the swap committed (a crash between swap and record), that is detected and
recorded rather than re-run. A migration abandoned instead with `migr resolve --rolled-back` releases
its stream and drops its copy by the recorded names, so it never leaves a slot retaining WAL.

## Where it lives

- [internal/capture/doc.go](../../internal/capture/doc.go), [capture.go](../../internal/capture/capture.go)
  — the change-stream contract that never imports a driver.
- [internal/engine/shadow.go](../../internal/engine/shadow.go),
  [shadow_run.go](../../internal/engine/shadow_run.go),
  [shadow_settle.go](../../internal/engine/shadow_settle.go) — the stages, the copy, the hold, the
  cutover, resume, abort and `Retire`.
- [internal/history/shadow.go](../../internal/history/shadow.go) — the `_shadows` state row: stage,
  cursor and position.
- [internal/driver/postgres/doc.go](../../internal/driver/postgres/doc.go),
  [internal/driver/mysql/doc.go](../../internal/driver/mysql/doc.go),
  [internal/driver/sqlite/doc.go](../../internal/driver/sqlite/doc.go) — each engine's capture,
  shadow and cutover (or its refusal).
- Operator guide: [zero-downtime, sections 4–5](../zero-downtime.md#_4-shadow-table-migrations).
  Related design pages: [the driver contract](./drivers.md), [the run model](./runs.md).
