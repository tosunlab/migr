# The run model

A migration describes a change; a run is one `migr` invocation carrying that change into a
particular database and recording that it did. This page explains the frame every run executes
inside — the lock, the batch, the ordinals — and the shapes a run can take: parts split around a
statement that cannot share a transaction, emulated steps compiled as the run reaches them, lock
waits that retry, failures that leave the schema either untouched or between states, and data-only
runs that page through a table a chunk at a time. The reference for what each operation costs under
load is [the zero-downtime guide](../zero-downtime.md); this page is about how a run is structured so
those costs hold.

## The frame a run executes inside

Every run does the same thing in the same order, and the order is the design. The executor checks
its options against no database first, because a clock or a planner found missing after the lock is a
lock held for nothing. Then it takes the migration lock, ensures the history table exists, reads the
log, reconciles it against the files on disk, and only then begins to run.

Three facts about the frame are load-bearing:

- **The lock is taken before any transaction, and released last, on a context that outlives the
  cancellation.** The lock is taken before `Ensure`, because two runs racing between the existence
  check and `CREATE TABLE` collide on a catalog index, and the advisory key is derived from schema
  and table names, so it needs no table to exist. It is released by a deferred call so it runs after
  a rollback rather than before it: PostgreSQL refuses every command in an aborted transaction, the
  one returning an advisory lock included, so a release that ran before the rollback would turn a
  failed migration into a failed release as well — and the second failure is the one an operator
  reads. The release runs on a context derived with `context.WithoutCancel`, so a cancelled run
  still hands its lock back.
- **State is read under the lock.** Reading before the lock leaves a window in which another run
  applies migrations and this one then executes a stale queue against a stale batch. `Ensure` must
  run before the read too, because an absent history table reconciles to zero statuses, so reading
  first reports "nothing to do" on every fresh database forever.
- **A batch belongs to one database.** A batch is one `migr` invocation against one database, and it
  is one more than that database's own last recorded run. No lock spans two databases, so there is no
  shared allocator; two databases in one `migr.yaml` get unrelated numbers. Within a batch,
  **ordinals number the runs, not the discovered migrations**, from one — so a queue that skipped two
  already-applied migrations still starts at one, and a rollback steps through no gaps. The pair
  `(batch, ordinal)` is the history table's primary key, which is why a rollback can be built on it:
  no two runs tie, and the order is total. See [internal/history/doc.go](../../internal/history/doc.go)
  for why the clock cannot stand in for that key.

An apply emits one migration at a time, because migration 5's operations may depend on the column
migration 4 just created. A rollback cannot be lazy: it runs newest first, so an irreversible
migration at position three would be met only after five and four had been undone, leaving a schema
nothing describes. So a rollback emits, inverts, compiles and refusal-checks its whole queue before
the first statement of any of it runs. Irreversibility is a property of the migration, not of the
run, so it is knowable before anything happens.

## A migration runs as parts

Some statements cannot run inside a transaction — `CREATE INDEX CONCURRENTLY` is why the opt-out
exists, and a `raw` operation's `no_transaction` flag is how a migration declares it. So before
anything runs, a migration's statements are divided into **parts**: consecutive statements that may
share a transaction become one part and run inside one; a statement that may not is a part of its
own and runs bare. A migration with no such statement is a single part — the one transaction that
brackets the whole step loop — so nothing about the ordinary case changed.

The history row rides with the work. Every part but the last commits on its own, so each writes a
**dirty row** saying how far the migration got — inside its transaction where it has one, so the row
commits with the statements, and straight after the statement where it does not. The **last part
writes the `applied` row**, inside its transaction where it has one. Each row takes the next ordinal,
the same way a chunked run's rows do, because the `(batch, ordinal)` key refuses two rows at one
position.

Grouping lives in the engine, not in a driver: it reads a statement's transaction flag and nothing
engine-specific, and three drivers must not reach three answers about the same statement list. The
split comment in [internal/engine/split.go](../../internal/engine/split.go) is the primary source for
this section.

## An emulated step is compiled as the run reaches it

An operation a driver can only perform against a live database — an emulation, a SQLite table rebuild
— arrives as a deferred plan step. The run walks a migration's steps in order and expands each
deferred one immediately before its statements execute, **inside the transaction of the part it
belongs to**. What the expansion reads is exactly the schema the steps before it left: the parts
before it committed, plus its own part's statements sent and not yet committed, which both expanders
already read through the open session.

Compiling the whole migration up front was the defect this replaced. Measured on SQLite, an
`add_primary_key` rendered before the `alter_column` ahead of it had run re-created the table without
the `NOT NULL` that `alter` had just written. Rendering a step late is distinct from deciding a
refusal: the whole-queue inversion a rollback does is unchanged, because irreversibility is a
property of the migration and must be met before anything is undone. What moved is *when a statement
is rendered*, not *when a refusal is decided*.

Two consequences fall out. A dirty run can no longer state a migration's total statement count, since
the operations it never reached are rendered from a catalog it never read — so its error reports how
many were still to be compiled. And a run holding any step compiled as it runs is **not resumable**:
the recorded index names a statement in the list *that run* emitted, and re-rendering an expansion
numbers a different list.

## Lock waits and retries

No DDL statement waits for a lock without a bound (CLAUDE.md invariant #12). Each statement runs
under `safety.lock_timeout`, and a statement that gives up is tried again with backoff —
`safety.lock_backoff`, doubling to a cap, with half of each delay random, `safety.lock_retries`
times. The randomness is injected: `internal/engine` may hold none, so `Exponential.Jitter` is a
caller-supplied function (see [internal/engine/retry.go](../../internal/engine/retry.go)). The only
failure the retry loop repeats is `driver.ErrStatementLockTimeout`, so a real refusal is never sent
twice. The operator-facing numbers and floors are in
[the zero-downtime guide](../zero-downtime.md#lock-timeouts-and-retries).

**What is rerun depends on what survived**, which the engine asks rather than assuming:

| The run that waited | What survived | What the retry does |
|---|---|---|
| transactional part, session has transactional DDL | nothing — the rollback undid it | reruns the migration from where this run began, steps restored so an emulated step expands again |
| transactional part, session's DDL commits as it goes | the statements before the one that waited | resumes at the statement that waited, keeping the expansions already run |
| a bare (no-transaction) statement | it ran; nothing rolled it back | not retried — the run stops dirty |
| a chunk | that chunk alone | reruns the chunk |

Nothing is written to the history between attempts; the last failure is recorded as any failure is,
wrapped in a `LockRetryError` saying how often it was tried.

**Why the last part always writes its row on a retry.** The last part's transaction also carries the
`applied` row, so on an engine whose DDL commits as it runs — or on a bare final statement — its
statements can survive while the row did not: the commit waited on a lock, or the history write did.
A retry skips every part whose statements all survived *except the last*; run again, the last part
sends none of its statements and writes the row they are still owed. A commit that waited therefore
loses only the `applied` row, never the schema change, and the retry supplies exactly that row.

A statement outside any transaction is the exception that proves the rule. Nothing rolled back what
it left, so it is not retried — unless an `Options.Repairer` inspects the failure and says the
statement may run again, at which point a lock wait there retries with the ordinary backoff and a
leftover-named failure retries at once.

## When a run stops: failed, dirty, resume, resolve

A failed run recorded as **failed** says the schema is unchanged and the next `up` may proceed. That
is true only when something took the statements back, so the executor records **dirty** instead when
the failing run's statements outlived the failure — on a bare statement, on an engine whose DDL
auto-commits, or in any earlier part that already committed. Branching on `TransactionalDDL` alone
would see only the auto-commit case and miss the bare statement and the earlier part, both of which
happen on PostgreSQL, so it would record a half-changed schema as `failed`. The index a dirty row records is the last statement that *succeeded*, one before the
failure's position, because a resume starts from it and an off-by-one replays a statement that
already ran.

A dirty migration blocks the next run until it is settled, and there are two ways to settle it, both
in [internal/engine/resolve.go](../../internal/engine/resolve.go):

- **Resume** carries the stopped run on in the direction it was going. It skips the statements that
  already ran — the prepared migration's `skip`, which its `migrationRun` starts from, counts
  through them without sending them, so a resume that stops again records an absolute index — and
  it rechecks before rerunning: a repairer is asked once more
  before the statement a crash last sent, so a run killed mid-build is carried on rather than failing
  on a name its corpse holds. A resume is refused on two digests: the source half moving is drift
  (exit 4), and the emitted-operation list hashing differently is `ErrNotResumable`, because a
  migration that branches on live data emits a different list the second time.
- **Resolve** records what an operator did by hand — `applied` or `rolled-back` — when a resume is
  not the answer. Resolution is **append-only**. The fold already clears a dirty run when a later
  `Applied` or `Resolved` row lands, so nothing is edited and no recorded checksum is rewritten,
  which is the only shape invariant #6 allows. A resolution copies the *recorded* source digest, so
  an operator who also edited the file gets the dirty state settled and the edit reported as drift —
  true, rather than laundered.

A failure aborts; it never undoes. The migrations that committed stay committed, the rest are never
asked what they do, and a rollback that fails partway leaves what it undid undone and what it had not
reached applied. The failure row is written after the transaction has rolled back, on the
cancellation-outliving context, and the write is joined into the failure rather than replacing it.

## Both directions, always

A `Down` is authored, derived, or declared irreversible with a reason, never silently absent
(invariant #10). The source is asked for the authored down first, because a down its author wrote
beats one the framework guessed at. A source reporting `ErrNoDownAuthored` has its up operations
inverted with `ir.ReverseAll` — deriving in the engine, not in each SDK, so three SDKs cannot reach
three different inverses for one migration. `ReverseAll` refuses whole rather than partially: a
partial reversal is worse than none.

Deriving has a hazard, and the engine closes it rather than hiding it. A derived down re-emits a
migration's up against a database where it is already applied; a migration that branches on live
query results can emit differently the second time, yielding an inverse of something that never ran,
and the history records only a digest. So `restorable.go` reads a live snapshot immediately before
each half runs and refuses a migration whose record of the schema the live schema contradicts — an
inverse of something that never ran lands there as an operation naming an object already present or
already gone (`UnrestorableError`; see
[internal/engine/restorable.go](../../internal/engine/restorable.go)). Authoring a down avoids it
entirely.

Destructive operations are gated per kind (invariant #7). `Destructive` reports every operation a
run's `Allowance` does not cover — what `migr.yaml` permits for the project plus what
`--allow-destructive` permits for the run — each with the object it would destroy. The gate reads the
mode: an apply refuses, a preview marks and exits 0, because `migr plan` is the one place an operator
learns what to permit. The up half alone is judged, since the inverse of `CreateTable` is
`DropTable`; a rollback is not gated, because gating it would make the permission mandatory for every
`migr down`. A server's own `Unsupported` verdict is checked the same way but in both directions,
since an operation the server cannot perform is just as unrunnable backwards. See
[internal/engine/destructive.go](../../internal/engine/destructive.go).

## Data-only migrations run in keyed chunks

A migration whose every operation is a data operation is marked by the planner to run in chunks. Its
run, in [internal/engine/chunk.go](../../internal/engine/chunk.go), reads the key from `Introspect`,
then loops: the pacer's verdict, one driver chunk, and that chunk's checkpoint — all in one
transaction. The checkpoint lives in a second table beside the log, one row per migration and
direction saying how far a run in progress got, written in the transaction of the chunk it describes
and deleted in the one that appends the `applied` row.

Because the checkpoint commits with the rows it describes, a run killed between two chunks leaves
exactly what a failed run does: a dirty row and a checkpoint. The next `up` carries it on only where
it was going up, a checkpoint names it, and both digests and the chunking still match; every other
dirty state is refused as before. Pacing is a seam — a `Pacer` is asked before every chunk, including
the first, and answers how many rows the next chunk covers and how long to wait. The `Lagged` pacer
reads replica lag on every call and answers "hold" while any replica is above the threshold, so a
chunked backfill does not outrun a replica. A held wait ends with the run's context, so
`safety.migration_timeout` and Ctrl-C bound it exactly as they bound a lock backoff.

## Phased steps and release gates

A change spread across deploys — expand, backfill, swap, contract — runs one step per deploy, and a
step must not run before the deploy that carries its predecessor has shipped. `Options.Gates` is
every step that waits on another, and `Options.Release` names the deploy this run belongs to. Before
a queued migration is asked anything, `Gated` judges it against the history as it stood before the
run, advanced by what this run has applied: a step **waits** while its prior step is not applied or
belongs to this same release, and the run then stops there with `Result.Held` and **no error** — a
change partway through its deploys is the normal state of one, and failing would fail every deploy
until it finished. Everything after a held step waits too, since order is kept, and a preview stops
at the same step and says so.

A queue holding any step needs a release (`ErrNoRelease` before anything runs), so every step is
recorded under one; the release is written in the transaction of the batch's first applied row. A
rollback and a resume are never held. On an engine whose DDL commits as it goes, a hold at or after a
swap carries a note that the swap is two commits — read from `TransactionalDDL`, never from a
driver's name. See [internal/engine/gate.go](../../internal/engine/gate.go). The operator-facing view
of this sequence is in
[the zero-downtime guide](../zero-downtime.md#_6-changing-a-column-across-deploys).

## Planning reads no clock

Anything that produces IR, plans, or SQL is deterministic (invariant #8): no `time.Now`, no
randomness, no map-order dependence. `forbidigo` bans `time.Now` everywhere outside `cmd/` and
`internal/cli/`, tests included, so the clock a history row needs is an `Options` field with no
default — a run given none is refused before it takes the lock. It is read once before a migration's
first statement and once inside the transaction just before the row is written, so the recorded
duration excludes the commit; a clock that steps backward is clamped to zero rather than failing a
migration that worked. The same discipline supplies the retry jitter as an injected function. The one
place the run asks a migration what it does — `Emit` — carries a `Mode`, so a preview and the run it
describes walk the same pipeline and differ only in whether `host.db.exec` is recorded or executed
(see [the protocol's plan mode](../protocol.md#_6-plan-mode)).

## Where it lives

- [internal/engine/doc.go](../../internal/engine/doc.go) — the run's order, apply vs. rollback,
  refusals, destructive and capability gates, the narrative behind every section above.
- [internal/engine/split.go](../../internal/engine/split.go) — parts, dirty rows, why a retry never
  skips the last part.
- [internal/engine/executor.go](../../internal/engine/executor.go),
  [internal/engine/retry.go](../../internal/engine/retry.go),
  [internal/engine/timeout.go](../../internal/engine/timeout.go) — the session, backoff, and the two
  deadlines.
- [internal/engine/restorable.go](../../internal/engine/restorable.go) — derived inverses checked
  against the live schema.
- [internal/engine/destructive.go](../../internal/engine/destructive.go),
  [internal/engine/gate.go](../../internal/engine/gate.go) — destructive gating and release gates.
- [internal/engine/chunk.go](../../internal/engine/chunk.go) — keyed chunks, checkpoints, pacing, and
  replica lag.
- [internal/engine/resolve.go](../../internal/engine/resolve.go) — resume and resolve.
- [internal/history/doc.go](../../internal/history/doc.go) — the states a run reconciles to and the
  `(batch, ordinal)` key.
