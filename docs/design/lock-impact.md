# The lock-impact model

migr refuses to make a running database wait without saying so first. Every operation a driver
compiles carries a verdict: what it costs a live server while it runs, on an ordered scale the
operator can set a ceiling against. This page explains why that cost is modelled separately from
whether the operation is supported at all, why a verdict is always a safe upper bound resolved from
the connected server, how a cost that depends on the table is confirmed before it is lowered, and how
the measurement suite keeps every declaration honest. The operator-facing tables and settings live in
[the zero-downtime guide](../zero-downtime.md); this is the reasoning underneath them.

## Two axes, kept apart

A driver answers two independent questions about each operation:

- **Support** — can the operation run at all? `Native`, `Emulated` with a named strategy, or
  `Unsupported` with a human-readable reason.
- **Lock impact** — what does it cost a live database while it runs? One of four ordered costs, or
  `unknown`.

These are two different facts and a single value would conflate them. SQLite before 3.35 cannot drop
a column directly, so it is `Emulated` by a table rebuild; that rebuild rewrites every row, so its
cost is `table_rewrite`. An operation can be natively supported and ruinous (a PostgreSQL retype), or
emulated and cheap. Collapsing the axes would force a driver to choose between reporting "I can do
this" and "this is expensive," when both are true and an operator needs both.

Keeping them apart also lets each axis move with the server version on its own schedule. SQLite's
`drop_column` gains native *support* at 3.35 while its *cost* stays `table_rewrite` throughout; MySQL
8's `add_column` holds steady *support* while its *cost* flips between instant and a rewrite by
version and by column type. A static table keyed by operation kind could answer neither, which is why
a verdict is produced by a rule that receives the whole operation, not looked up by name.

A verdict is unforgeable: its fields are unexported and `Native`, `Emulated`, and `Unsupported` are
the only constructors. An emulation with no strategy or a refusal with no reason degrades to a
refusal that names the omission, so the conformance rule "compilable or refused with a reason, no
third possibility" is checkable because the third possibility cannot be written.

## The ordered costs

Lock impact is a four-value scale, cheapest first, plus one label that is not a fifth cost:

| Cost | What a client sees |
|---|---|
| `lock_free` | Nothing. Reads and writes proceed. |
| `brief_exclusive` | An exclusive lock for a metadata-only moment — and for however long the statement waits to acquire it. |
| `long_exclusive` | An exclusive lock held for work that grows with the table. |
| `table_rewrite` | Every row is rewritten to new storage, clients blocked for the duration. |
| `unknown` | `raw` only: migr cannot know what the statement does, and assumes the worst. |

The cost names how long the lock is held, not how strong it is. "Instant" DDL — PostgreSQL's stored
default from version 11, MySQL's `ALGORITHM=INSTANT` — is `brief_exclusive`, never `lock_free`: it is
metadata-only once it holds the lock, but it still asks for an exclusive lock and still waits for it.
Calling it `lock_free` would promise a client never waits, which is false the moment another
transaction holds the table.

`unknown` is a declaration of ignorance, not a rank. A `raw` operation is opaque to the framework by
definition, so PostgreSQL declares it `unknown` permanently and every other driver does the same; a
driver with every other operation classified still has that one. For every threshold comparison
`unknown` ranks equal to `table_rewrite` — the pessimistic reading — while rendering as its own word
so the driver's confidence is shown honestly. Ranking it *above* `table_rewrite` would leave no
ceiling an operator could set to accept it, and a safety gate with no opt-out is one people switch
off; ranking it below anything would fail open. An *unrecognized* impact — the zero value, or a word
from a newer peer — outranks even a declared `unknown` and satisfies no ceiling at all: a driver that
said `unknown` made a statement and earns the opt-out, a bug earns nothing.

See the generated per-engine cost tables in
[zero-downtime §2](../zero-downtime.md#_2-what-each-operation-costs); a test fails when a table and a
driver's declaration disagree, so what you read there is the verdict `migr plan` prints.

## A verdict is a safe upper bound

Under-reporting a cost is worse than refusing the operation. An `Unsupported` verdict stops the
migration with a reason; a cost reported too cheap lets `migr up` run an operation an operator vetoed
and take an outage. So the whole model fails toward the pessimistic answer. Invariant #13 states it:
when the cost cannot be determined, report the worst; never silently degrade a verdict.

Version-dependence is resolved once, at `Open`. A driver detects the server version when it opens a
connection and builds a capability set already specialised to that server, its rules closing over the
version. There is no version parameter anywhere — no way to hold a set detached from the server it
describes, and no way to classify against a server nobody is talking to. The consequence: `Resolve`
takes no context, does no I/O, and returns no error, which is exactly what lets `migr plan` annotate
every statement without touching a database, and lets the version-dependent cases be tested with no
server at all — two sets built for two versions, asked the same question, disagreeing.

There is deliberately no connection-free baseline set. One would have to answer questions like
SQLite's 3.35 cutover before knowing the server, which is the confidently-wrong verdict this model
refuses. Because `Conn.Capabilities` cannot return an error, a set that will not build fails the
connection rather than surfacing a bad verdict later.

## A cost that holds only for some tables

Some costs depend on the table, not on the operation. MySQL adds a column instantly to a plain table
but rebuilds a `ROW_FORMAT=COMPRESSED` one, a `FULLTEXT`-indexed one, or one that has reached 64
instant row versions — and none of it warns, because a bare `ALTER TABLE` quietly takes the slower
path. `Resolve` cannot see a table, so it declares the dearer cost and records the cheaper one with
the condition it holds under:

- `Lock()` reports the dearer cost — the one every ceiling compares against.
- `Unless(lower, condition)` records the cheaper cost and what must be true of the table for it.
- Only a session that has read the table may lower it, through `driver.Assessor`; `Confirmed()`
  returns the verdict at its cheaper cost, leaving support and strategy untouched because only the
  cost was ever in doubt.

A malformed condition returns the verdict unchanged, which again fails toward the dearer cost. The
fact that lowers it may itself be unreadable: MySQL's instant-row-version count needs the `PROCESS`
privilege, and a session without that grant never lowers the verdict, because the fact it would need
is unread.

This is why `migr plan` and the run can read a cheaper number than `migr validate --require-safe`.
`validate --require-safe` reads no table state, so a table-dependent operation stays at its declared
worst; `migr plan` and the engine, which hold a live session, assess the table through the Assessor
and lower it where the condition holds. Assessing a verdict against a table is I/O, so it belongs to
the preview and the run, never to `Compile`. The wire carries `Lock()` alone — a runtime has no table
to read, so the condition would be a fact it could do nothing with.

## Rewrites charge their own cost

A driver may compile an unsafe operation into a safer sequence of statements. PostgreSQL builds an
index `CONCURRENTLY` instead of under a `long_exclusive` lock; it adds a check or a foreign key as
`NOT VALID` and then `VALIDATE`, splitting a long table scan out of the exclusive window. When a
rewrite applies and its name is switched on, the plan step's statements become the safer sequence and
the step records which rewrite it was, why, and how many statements the operation declared — so "one
declared operation became three statements" is printable.

The plan charges the step at the rewrite's cost, not the declaration's. `add_index` declared
`long_exclusive` runs `CONCURRENTLY` and is charged `lock_free`; `add_check` declared
`long_exclusive` runs the `NOT VALID`/`VALIDATE` pair and is charged `brief_exclusive`. The verdict
itself stays the declaration, so the plan can show what the rewrite saved, and a deferred expansion
keeps it. The switches live under `safety.rewrites.*` — `concurrent_index`, `not_valid`,
`not_null_check`, and so on — with `safety.auto_rewrite: false` turning all of them off at once; the
per-engine tables name the key beside each rewritten cost.

A step is the pair (operation, statements) precisely so a rewrite can replace the statements while
keeping the operation: `Plan.At` turns a statement position back into the operation it came from,
which invariant #9 needs so an error names the operation, and which a flattened statement list cannot
answer.

## Free on a table the migration just created

`Step.Lock()` is the one cost a gate and a plan read, and it resolves in order:

1. **`brief_exclusive`** for a step performed through a shadow table, whose one lock is the rename at
   cutover.
2. **Nothing** when every table the operation locks was created by this same migration. Nothing can
   be waiting on a table that did not exist when the migration began, so the operation costs
   `lock_free`, and it is never rewritten — a rewrite's bare statements would split the migration for
   nothing but lost atomicity.
3. **What the driver declares for the referenced table** when the operation's own table is new but a
   table it references is not (below).
4. **`brief_exclusive`** for a step of a data-only migration run in chunks, where its declared cost
   is dearer (below).
5. Otherwise the **rewrite's cost** where the step was rewritten, and the **verdict's** cost where it
   was not.

A foreign key is the interesting case because it locks the table it references as well as its own. It
is free only where the migration created *both* tables. A key from a new table to an *existing* one
is charged what the driver declares the operation costs the referenced table: `brief_exclusive` on
every engine migr supports, held to that under load by the suite below, rather than the
`long_exclusive` or `table_rewrite` the key costs a table that already has clients. A driver that
declares nothing is charged its whole verdict. A key dropped without its recorded definition is
never free, because nothing says which table it referenced. `Verdict.Referencing` is where a driver
declares what an operation costs the other tables it locks, and `Referenced()` reads it back, never
above `Lock()`.

Data operations (`data_copy`, `data_backfill`, `data_transform`) declare the cost of a single
statement, which is a `table_rewrite` or `long_exclusive`. In a data-only migration they run in keyed
chunks of `safety.chunk_rows`, each its own short transaction, so `migr plan`, `migr validate
--require-safe` and the run judge them at `brief_exclusive`, printed as `brief_exclusive (declared
table_rewrite, one chunk at a time)`. The same operation beside a schema change runs as its single
declared statement and is judged there.

## The gate

`safety.max_lock_impact` is the ceiling. A step whose `Lock()` exceeds it is refused by `migr plan`
and `migr validate --require-safe` with exit code **5** (see the
[exit-code matrix](../zero-downtime.md#exit-codes-a-pipeline-should-branch-on) and the gating guide at
[zero-downtime §7](../zero-downtime.md#_7-gating-ci-on-lock-cost)). The comparison refuses when it
cannot tell: a verdict is within a ceiling only when the ceiling is a recognized value and the
verdict's severity is at most the ceiling's.

The ceiling may be set to any of the four costs but never to `unknown`. `unknown` is a verdict a
driver reports, not a ceiling an operator configures, so the two value sets are deliberately separate
and `max_lock_impact: unknown` is refused by the same code path that catches a typo. An operation
declared `unknown` — only `raw` — therefore clears no ceiling and is refused by any `--require-safe`
run; permitting it is a destructive-operation decision, not a lock-impact one.

## How a declaration is held honest

A verdict is a promise about what a client waits, so the
[zero-downtime conformance suite](../../test/conformance/zerodowntime/doc.go) measures a client. It
runs every operation, up and down, through the same `engine.Apply` and `engine.Rollback` that
`migr up` uses — every rewrite on, chunking, retries, assessment — against a seeded wide table while
eight readers and eight writers keep working it, and asks one question of each direction: did any
client query take longer than the budget while it ran?

The judgment reads `plan.Step.Lock()`, assessed as a run assesses it, taking the worst step as the
direction's promise:

- `lock_free` and `brief_exclusive` **promise no client waits**: a query past the budget fails the
  run, naming the operation, direction, declared cost and the query that waited.
- `long_exclusive`, `table_rewrite` and `unknown` **say a client will wait** and pass whatever was
  measured. A cheap operation declared at its worst passes as a logged over-report, because
  over-reporting costs a flag and under-reporting costs an outage.

The budget is 1.5 s (`MIGR_ZERODOWNTIME_BUDGET` overrides it), set that wide because MySQL's
`lock_wait_timeout` takes whole seconds and a `brief_exclusive` statement there may hold a client for
one by design; a tighter budget would fail an honest verdict. Before each operation the load runs
alone, and a server whose own noise floor reaches the budget fails, since it cannot be judged at it.
The worst *kept* promise measured anywhere was 206 ms (PostgreSQL's concurrent `add_index`). A kind
no case reaches fails the run, so a new operation is met here the day it is added.

## Where it lives

- [internal/capability/doc.go](../../internal/capability/doc.go) — the two axes, verdict
  construction, and why `unknown` ranks as it does.
- [internal/capability/verdict.go](../../internal/capability/verdict.go) — `Native`/`Emulated`/
  `Unsupported`, `Unless`/`Confirmed`/`Lowest`, `Referencing`/`Referenced`.
- [internal/capability/lock.go](../../internal/capability/lock.go) — the ordered costs, severities,
  `Ceilings` vs `Impacts`, and `AtMost`.
- [internal/plan/doc.go](../../internal/plan/doc.go) — `Step.Lock()`, rewrites, and free operations on
  newly created tables.
- Driver declarations: [postgres](../../internal/driver/postgres/doc.go),
  [mysql](../../internal/driver/mysql/doc.go), [sqlite](../../internal/driver/sqlite/doc.go), and
  their lock tables in [postgres.md](../drivers/postgres.md), [mysql.md](../drivers/mysql.md),
  [sqlite.md](../drivers/sqlite.md).
- [test/conformance/zerodowntime/doc.go](../../test/conformance/zerodowntime/doc.go) and
  [judge.go](../../test/conformance/zerodowntime/judge.go) — how a declaration is measured and judged.
