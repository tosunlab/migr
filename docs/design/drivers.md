# The driver contract

This page explains the boundary between migr's engine and the code that speaks to a database. It
covers why a `Driver` carries no connection while a `Conn` carries everything that needs one, why a
session is pinned rather than pooled, how transactions and the migration lock are shaped, how a read
is kept read-only, and how a driver says more than the minimum through optional interfaces without
the engine ever learning its name. The reference for each engine is its own page —
[PostgreSQL](../drivers/postgres.md), [MySQL/MariaDB](../drivers/mysql.md),
[SQLite](../drivers/sqlite.md) — and this page is why the contract they implement is shaped the way
it is.

The whole subtree obeys two rules from [CLAUDE.md](../../CLAUDE.md) (invariants #2 and #3): drivers
never import one another, so shared logic moves up into [internal/driver](../../internal/driver/doc.go),
and raw SQL appears nowhere else in the codebase.

## A pure Driver, a session for everything else

`Driver` answers only what needs no database. `Name` reports the registered name, `Compile` turns a
neutral operation into engine statements, and `Open` connects and returns a `Conn`. `Capture` opens
a replication-log stream on a connection of its own. Everything else — reading the schema, taking
the lock, running a statement, reporting capabilities, recording history — lives on the `Conn` that
`Open` returns.

`Compile` is deliberately pure: no context, no connection, no clock. That is what lets `migr plan`
print statements without touching a database, and what lets golden tests run with no engine
installed. The `Compiler` interface exists to name exactly that pure half.

An earlier sketch put `Introspect`, `Lock`, and `History` on `Driver` with the connection passed as
a parameter. That shape made `pgDriver.Introspect(ctx, mysqlConn)` a type-correct program, left
`History()` with no connection to bind to, and gave the connected server's version — which the
lock-impact model must read from the server rather than from documentation — nowhere to live. Making
the connection the receiver removes all three problems. Capabilities and history therefore sit on the
session: a driver builds both inside `Open` after detecting the version, so neither method takes a
context or returns an error. A set that will not build fails the connection instead.

## One pinned session, not a pool

A `Conn` is one pinned database session, never a pool, and the migration lock is the reason.
PostgreSQL's session advisory lock belongs to a backend: acquiring on one pooled connection and
releasing on another silently fails to release — it satisfies the deferred-release requirement
(invariant #11) while breaking the property that requirement exists to guarantee. A driver whose
client library pools (`database/sql` on MySQL and SQLite) must pin one connection for the lock's
lifetime.

`Unlock` is safe to call more than once, so an early explicit release and a deferred one never
double-release. It returns an error because a failed release leaves the lock held until the session
ends.

## Transactions are closures

`Transact` takes a closure rather than returning a handle:

```go
Transact(ctx context.Context, work Work) error
```

The driver brackets the transaction, so rollback on error and rollback on panic are structural rather
than remembered. It commits only when `work` returns nil. The release path applies
`context.WithoutCancel` once inside the driver instead of at every call site, and "a migration is
recorded before its transaction commits" becomes the last line of the closure body rather than a hook
that would be nil at every call site.

Deciding which statements share a transaction is not the driver's job. That is grouping: it reads one
flag, `Statement.NoTransaction`, and lives in [internal/engine](../../internal/engine/doc.go) so that
three drivers cannot reach three answers about one statement list. A driver sets the flag from a raw
operation's `no_transaction` and from nothing else, and refuses a `NoTransaction` statement sent
inside an open transaction. A second transaction on one session is refused, and so is one the driver
did not open.

## The migration lock

The lock is taken by `Lock`, which returns the `Unlock` that must always run. It is acquired **before**
the transaction begins, so deferring both in that order makes the rollback run before the release.
PostgreSQL refuses every command in an aborted transaction, including the one that gives an advisory
lock back, so the reverse order would turn a failed migration into a failed release.

The release path must not inherit a canceled context, or it fails exactly when it matters most:

```go
defer func() { err = errors.Join(err, unlock(context.WithoutCancel(ctx))) }()
```

Giving up on the lock is the sentinel `ErrLockTimeout`, which every driver reports because the CLI
cannot name a driver (invariant #1) and exit code 3 is otherwise unreachable. A driver may wrap it —
PostgreSQL adds the advisory key an operator matches against `pg_locks` — as long as the sentinel
survives `errors.Is`.

A statement that spends `safety.lock_timeout` waiting for its own lock is a different failure, named
by `ErrStatementLockTimeout`. Each driver wraps its engine's own answer (PostgreSQL's `55P03`,
MySQL's `1205`, SQLite's `SQLITE_BUSY`) so the engine can retry it after a backoff. The migration
lock is never retried that way: it waits once, within `lock.timeout`, because PostgreSQL's lock
manager is a fair FIFO queue and re-acquiring would move a session from the front of the queue to the
back.

The lock must die with its session or carry a staleness rule, so a crashed run never leaves a lock no
one can release:

| Engine | Primitive | Recovery |
|---|---|---|
| PostgreSQL | session-level two-key advisory lock (`pg_advisory_lock`) | dies with its backend; no recovery code |
| MySQL / MariaDB | server-global user lock (`GET_LOCK`) | dies with its session; no staleness rule |
| SQLite | an `flock` on `<db>-migr.lock` (`LockFileEx` on Windows) | the kernel drops the `flock` when the owner dies; the record in the file is what a failed wait reports, and a second opinion where `flock` cannot be trusted: a granted lock whose record names another live process on this host is given back, since that cannot happen where `flock` is enforced |

The holder of a lock is read only after a wait has already failed, so a report names who holds the
lock now rather than provably who blocked this run. Because the three engines measure three different
things — PostgreSQL a session age, SQLite the hold itself, MySQL the holder's time in its current
state — the duration carries a label saying what was measured, and an unlabeled one renders as a
driver bug rather than a misleading number.

## A read is read-only because the server says so

`Query` runs a migration's own read and is read-only by server enforcement, never by a keyword check,
because a keyword check is exactly the kind of thing that passes `SELECT ... FOR UPDATE` and
`PRAGMA user_version = 5`. A write refused this way is not a bug: it is classified into
`ErrNotReadOnly`, which lives on the contract because the runtime host cannot name a driver.

| Engine | How the read is held read-only | What a write becomes |
|---|---|---|
| PostgreSQL | `BeginTx` with `AccessMode: ReadOnly` | SQLSTATE `25006` → `ErrNotReadOnly` |
| MySQL / MariaDB | a read-only transaction **plus** `transaction_read_only` pinned around it, since DDL implicitly commits and would otherwise slip the read-only transaction; `FOR UPDATE` refused | error `1792` → `ErrNotReadOnly` |
| SQLite | `query_only` set for the read, and the read is a single statement split with `sqlite3_complete` so a second statement cannot turn `query_only` off | `SQLITE_READONLY` → `ErrNotReadOnly` |

`Perform` is the write counterpart: it runs a migration's own statement and reports how many rows it
changed. Its arguments are bound, not concatenated, in the engine's own placeholder style.

## Emulation needs a session

Some operations cannot be compiled without reading the database first — a driver has to see the
catalog before it can emit the right statements. `Compile` reports this with `ErrNeedsSession`
(carried by `NeedsSessionError`, which names the driver, the kind, and what it has to read first),
and the session implements `Expander`:

```go
Expand(ctx context.Context, op ir.Operation) ([]Statement, error)
```

The engine expands such a step as the run reaches it, inside the migration's transaction, so the
statements are produced against the same database state they run against. This is the shape the
optional interfaces below reuse: a pure method where the answer needs nothing, a session method where
it needs the database.

## The optional interfaces

A driver says more than the minimum by also implementing optional interfaces. The engine type-asserts
for each; a driver that does not implement one simply cannot do that thing, and the preflight names
the absence rather than discovering it at a call. The principle is CLAUDE.md §11: extend the
capability system, never branch on a driver's name in the engine, and prefer an honest
`Unsupported` over a clever emulation.

| Interface | On | What it lets a driver say |
|---|---|---|
| `Expander` | session | produce the statements for an operation its `Compiler` cannot, against this database |
| `Assessor` | session | lower a lock verdict where the table itself meets the condition the cheaper cost needs |
| `Rewriter` | session | perform an operation as a safer statement sequence, named by a `RewriteName` that `safety.rewrites` can switch off, reading nothing because the version was detected at `Open` |
| `Chunker` / `ChunkCompiler` | session / driver | run, and render for a report, a data operation one keyed chunk at a time |
| `Shadower` | session | change a table through a shadow copy kept current from the replication log, and take the brief lock for the cutover so the engine never learns how a server locks for a swap |
| `CaptureKeeper` | session | list and drop the orphaned replication slots a stream left behind (PostgreSQL's alone) |
| `Repairer` / `InvalidIndexReader` | session | clean up what a non-transactional statement left behind, which no rollback can, and list the unusable indexes a failed concurrent build left |
| `LagReader` | session | report how far each replica of this server trails, which a pacer holds a data migration behind |
| `Lexer` | driver | declare how this dialect quotes and comments, which is all a `.sql` migration is split into statements by |

`Capture` is different: it is mandatory on `Driver`, not optional, and it opens its stream on a
connection of its own rather than the pinned session. A replication stream outlives individual
statements and must be closed even while the migration session is healthy — a PostgreSQL slot left
open retains WAL until the disk fills — so tangling its lifetime with the session's would make one
leak an outage. MySQL and PostgreSQL implement it (binlog and logical decoding); SQLite always
refuses.

A driver that cannot perform an operation says so one way, with `UnsupportedError`
(`errors.Is(err, ErrUnsupported)`). The conformance suite asserts the biconditional: an operation is
either compilable or refused with a reason, with no third possibility, and `Compile` must refuse
exactly the operations the capability set refuses.

## Registration is explicit

Only [cmd/migr](../../cmd/migr/drivers.go) names a concrete driver. It builds a `Registry` and calls
`Register`, which returns an error on a duplicate name:

```go
registry := driver.NewRegistry()
if err := registry.Register(postgres.Name, postgres.New); err != nil {
    return nil, err
}
```

There is no `init()` self-registration and no blank import, because neither can report a duplicate-name
error, and panicking terminates with exit code 2 — which this project has already assigned to
validation failure, making a wiring bug indistinguishable from a bad migration to anything reading
exit codes. A `Registry` is a value, so two of them share no state and tests need no reset hook. The
registry is also the one place a driver name is ever checked: `migr.yaml` deliberately does not
validate driver names against a list, because that would require core to know which drivers exist.
depguard denies the `internal/driver/` prefix everywhere except `cmd/migr`, which is what keeps a
driver package able to register only itself and keeps drivers from importing one another.

## The history store contract

A driver's `Conn` returns a `history.Store` from `History()`, already bound to the session. The store
is defined in [internal/history](../../internal/history/doc.go), which contains no SQL and never will:
the history table is created through driver-compiled IR, and this package is the one place its shape
is written down, so three engines cannot invent three tables. `internal/history` never imports
`internal/driver` — the dependency runs one way, and naming `history.Store` on `Conn` is what makes
the reverse an import cycle the compiler refuses.

The table is a log, not a state. Every run appends a row — applied, failed, dirty, resolved,
rollbacks included — and nothing is ever updated or deleted, which is what invariant #6's "never
silently rewrite" rests on. Each write method owns its outcome, so a caller cannot record a failure
marked applied: `Record` writes `Applied` inside the migration's transaction, `MarkFailed` writes
`Failed` after a rollback, `MarkDirty` writes `Dirty` with the last statement that succeeded, and
`MarkResolved` writes `Resolved` with the operator's reason.

The current state of a migration is folded from that log by `Reconcile`, by comparing the records
against the files on disk. The run axis (`Outcome`: applied, failed, dirty, resolved) and the derived
axis (`State`) are deliberately kept apart, and `State` has six values that a command switches on
with no default, so a new one breaks the build until every command handles it:

| State | What the fold found |
|---|---|
| `applied` | a run left it applied and the file still hashes the same |
| `pending` | the database does not carry it |
| `missing` | the database carries schema no file can explain |
| `drifted` | the database carries it, but the source digest disagrees — exit code 4 |
| `dirty` | a run left the schema between states, and the next command refuses until it is resolved |
| `waiting` | a dirty forward run whose shadow table is being held in sync |

`Read` takes a `Reader` — `List` alone — rather than a full `Store`, which states invariant #6 as a
signature: reconciliation cannot write, cannot `Ensure`, and cannot repair. A missing history table
is a value, `ErrNoTable`, that every store owes on every read path, because reading a missing table
as "no runs" would make a fully migrated production database look virgin and re-run everything.

## Where it lives

- [internal/driver/doc.go](../../internal/driver/doc.go) — the contract and its reasoning
- [internal/driver/driver.go](../../internal/driver/driver.go) — `Driver`, `Conn`, `Compiler`, `Expander`, `Assessor`, `Statement`
- [internal/driver/error.go](../../internal/driver/error.go) — `ErrUnsupported`, `ErrNeedsSession`, `ErrNotReadOnly`
- [internal/driver/rewrite.go](../../internal/driver/rewrite.go), [chunk.go](../../internal/driver/chunk.go), [shadow.go](../../internal/driver/shadow.go), [repair.go](../../internal/driver/repair.go), [lag.go](../../internal/driver/lag.go), [capture_resource.go](../../internal/driver/capture_resource.go), [lexicon.go](../../internal/driver/lexicon.go) — the optional interfaces
- [internal/driver/registry.go](../../internal/driver/registry.go) and [cmd/migr/drivers.go](../../cmd/migr/drivers.go) — the registry and the one place drivers are named
- [internal/history/doc.go](../../internal/history/doc.go) and [internal/history/store.go](../../internal/history/store.go) — the history store contract and reconciliation
- [internal/driver/postgres](../../internal/driver/postgres/doc.go), [mysql](../../internal/driver/mysql/doc.go), [sqlite](../../internal/driver/sqlite/doc.go) — the three implementations
