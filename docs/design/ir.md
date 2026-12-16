# The Operation IR

A migration in migr says *what* changes — `CreateTable("users")`, `AddColumn(...)` — and
never *how*. Between the language SDK that author writes in and the driver that talks to a
database sits one neutral representation: the Operation IR. This page explains why that
boundary exists, why types in it are logical rather than native, how every SDK is held to the
same bytes, and how checksums, reversal and the differ all build on the IR being exact. The
field-by-field reference is [`docs/ir.md`](../ir.md); this page is the reasoning behind it.

## Why an IR and not SQL

migr supports PostgreSQL 16/17, MySQL 8.0, MariaDB 11.4 and SQLite, and promises the same
migration runs on all of them. A migration that emitted SQL would have to pick a dialect, and
`ALTER TABLE ... ALGORITHM=INSTANT` means nothing to SQLite. So a migration emits operations
instead, and each driver compiles them to its own SQL. Database independence is not a feature
layered on top; it is the reason the IR exists at all.

The IR is also the only thing that crosses the boundary between an author's language and a
database. Nothing else does. That single chokepoint is what lets the capability system, the
planner, the checksum and the differ all work against one representation rather than against
three dialects of SQL.

### Logical types only

A migration never names a native type. It says `string(255)`, `int32`, `decimal(10,2)`,
`timestamptz`, `uuid`, `json`, `enum(...)`; each driver maps those to its own catalog. The
type system lives in [`internal/schema`](../../internal/schema/doc.go), and its grammar and
the eighteen kinds are specified in [`docs/ir.md` §5](../ir.md#_5-logical-types).

A logical type has exactly one spelling. A `Type` marshals to the same string it parses from —
`decimal(10,2)`, not a nested object — so a golden file stays readable and there is a single
code path that can be wrong. Parsing normalizes whitespace, keywords are lowercase, and an
uppercase name is rejected rather than quietly accepted as a second way to say the same thing.
Uniqueness is load-bearing: if two SDKs could spell one type two ways, they would emit
different bytes for the same schema, and the byte-identical guarantee below would not hold.

What the type system deliberately does *not* check is upper bounds — PostgreSQL caps decimal
precision at 1000, MySQL at 65 — because those are engine differences, and CLAUDE.md §11 puts
engine differences in the capability model, not in a type system that has to hold for every
engine at once. `array(array(int32))` parses; whether a given engine supports it is that
driver's declaration to make.

## Language independence is a byte guarantee

Every SDK emits *byte-identical* IR for the same migration. This is not "semantically
equivalent" — it is the same bytes, because the IR is hashed and a different byte is a
different checksum. Two things make it mechanical:

- **One encoder, specified.** [`docs/ir.md` §3](../ir.md#_3-encoding) fixes key order (the `op`
  discriminator first, then declaration order), whitespace, and escaping. The Go SDK does not
  use `encoding/json` directly: that escapes `<`, `>` and `&` even inside a `MarshalJSON`
  result, while JavaScript's `JSON.stringify` does not, so a check expression like
  `total >= 0` would serialize to different bytes in the two SDKs. `ir.Marshal` turns that
  escaping off and rewrites U+2028/U+2029 back to UTF-8, matching the spec.
- **Spec tests and conformance suites.** The JSON examples in `docs/ir.md` are read back
  through [`internal/ir`](../../internal/ir/doc.go) by `spec_test.go`, so every example is a
  conformance vector and none can drift. The same test asserts every operation has a section,
  which makes the documentation half of CLAUDE.md invariant #4 automatic. Across SDKs, the
  runtime conformance suite (`test/conformance/runtime`) pins manifests every SDK must match
  byte for byte, in both directions and both modes.

Because the emitted bytes are a compatibility surface, ordinary refactors in the IR package are
breaking changes: reordering a struct field, adding one without `omitempty`, or changing how a
logical type renders changes the checksum of every applied migration in every installation.

### SDKs emit through the protocol, not in-process

An SDK does not call into the engine. A migration runs as a child process and reports each
operation over the runtime protocol: `host.schema.apply` carries one operation, and the
[`internal/runtime`](../../internal/runtime/doc.go) host writes it into a recorder. Go is not a
privileged case — it goes through the same pipe as every other language, so one code path keeps
them all honest. The recorder accumulates operations in arrival order, in both plan and apply
mode, which is what lets those two modes be provably identical rather than merely similar. See
[`docs/protocol.md`](../protocol.md) for the wire contract.

Attribution — the file, line and function an operation came from — travels over the protocol
for error messages, but never reaches the IR document. A call site is a machine-specific path;
hashing it would make a migration read as drifted on CI and clean on a laptop, and the Go and
TypeScript SDKs report call sites differently anyway. A recording marshals to exactly the
operations array.

## Versioning: per operation, oldest that carries it

The IR is versioned, and the version is read *per operation*. A document is stamped with the
oldest `irVersion` that carries every operation it holds — `VersionOf` takes the maximum of
each operation's `Since`. A document that uses only version-1 operations stays stamped
`irVersion 1`, so its bytes are exactly what they were, and its checksum does not move when a
later version ships.

| `irVersion` | Adds |
|---|---|
| 1 | The base operation set and reversal |
| 2 | The three data operations (`data_copy`, `data_backfill`, `data_transform`) |
| 3 | `raw`'s `no_transaction` flag |

Since version 3, `Since` reads the operation, not just its kind: a `raw` carrying
`no_transaction` is version 3, a plain `raw` is version 1. Each version is a superset of the
last, so one build reads all three.

The envelope is read version-first. `UnmarshalDocument` checks `irVersion` *before* decoding
operations, because a document from a future version likely contains an operation this build
has never heard of; decoding first would report that unknown operation, which is true, useless,
and points at the wrong problem. A missing `irVersion` is an error and is never defaulted to 1 —
assuming a version is how a mismatch becomes a migration that reports success having done less
than it said. Unknown fields are rejected for the same reason.

A breaking change — bumping the version — means updating the spec and the conformance suites
in the same change ([`docs/ir.md` §10.2](../ir.md#_10-2-what-is-a-breaking-change)), and bumps
only happen when operations genuinely reshape. Adding an operation is the five-part change
CLAUDE.md invariant #4 names ([`docs/ir.md` §10.3](../ir.md#_10-3-adding-an-operation)): the type
plus a round-trip test, a `Compile` in every driver or an explicit `Unsupported` with a reason,
a golden file per driver, a defined reverse, and a `docs/ir.md` entry.

## Reversal, `from`, and `raw`

migr runs both directions, always (CLAUDE.md invariant #10). `Reverse` sits on the operation
interface beside `Destructive`, so a new operation cannot compile without answering what undoes
it. Every add or create has a matching drop — the original set was missing them for unique,
check and primary key, which would have made adding a unique constraint permanently
un-rollbackable.

### Destructive operations carry `from`

An operation that destroys information it does not otherwise record carries an optional `from`
payload holding what it replaced. Supplied, it inverts exactly; absent, it is irreversible with
a reason naming the field that would fix it, never a bare "irreversible". A hand-written
migration often cannot populate `from` and then says so rather than guessing. The differ, which
knows both sides of a change exactly, fills every one — see below.

`from` is trust, not proof ([`docs/ir.md` §8.2](../ir.md#_8-2-from-is-trust-not-proof)). It
records a prior state the engine never verified, so `engine.Unrestorable` checks a derived down
against the live schema before anything runs.

`ReverseAll` inverts a list and reverses its order, but only if every operation in it can be
inverted — a partial reversal that stops halfway is worse than refusing to start. The engine
calls it only for a migration whose source authored no down of its own; an authored down always
beats a derived one. Failing whole is what lets a rollback refuse before undoing anything.

Two cases are easy to get subtly wrong, both because an omitted field means "leave it alone":
reversing "set a default" must restore "no default" as an explicit `DropDefault`, and
`create_view` with `or_replace` inverts to a restoration only when the prior query was recorded
and refuses otherwise, since it may have overwritten an existing view.

### `raw` and why it is `unknown`

`raw` is the driver-scoped escape hatch: SQL migr cannot read, targeting a named driver so that
running it on another engine fails at validation rather than at execution. Because its effect is
unknowable to the framework, it is destructive by classification, has no derived inverse, and —
on the lock axis — is the sole operation declared `unknown`, which ranks as the worst possible
verdict. migr cannot measure what a statement it cannot read will do, so it assumes the worst
rather than under-reporting lock cost. See
[`docs/zero-downtime.md`](../zero-downtime.md#lock-cost) for the lock scale.

`add_check` expressions and `create_view` queries are the other places engine SQL leaks into
the IR. There is no neutral expression language in v1, and both operations are in the v1 set;
they do not translate between engines, and the snapshot model treats them as opaque text.

## Data operations

Three operations move or rewrite rows rather than change shape
([`docs/ir.md` §7](../ir.md#_7-the-operation-set)):

| Operation | What it does | Destructive | Inverse |
|---|---|---|---|
| `data_copy` | Inserts every row of one table into another, column by named column | no | none — author a `Down` |
| `data_backfill` | Fills a column's NULLs with a literal or a neutral function | no | none — author a `Down` |
| `data_transform` | Rewrites one column from another through a neutral function (`copy`, `lower`, `upper`, `trim`) | yes | none — author a `Down` |

None of the three records enough to invert: which rows were NULL, or what a column held before
it was overwritten, is recorded nowhere, so each asks the author for a `Down`. `data_backfill`
and `data_transform` carry the column's logical `type` because an engine cannot render a value
without it — MySQL refuses `'true'` into the `tinyint(1)` a `bool` is. The function set is
closed; a fifth function is a format change and needs a version bump. A data-only migration
runs each in keyed chunks over its source's primary key.

## Checksums: two halves, one job each

A checksum is hashed over the IR and the source, in the `migr1` scheme
([`internal/checksum`](../../internal/checksum/doc.go)):

```
migr1:<64 hex of the normalized source>:<64 hex of the emitted IR>
```

The two digests answer different questions, and only one can answer it offline:

- **The source digest decides drift.** Recomputing it needs the file and nothing else, so
  `migr status` can resolve every migration without a language toolchain or a database. The
  source is the file's raw bytes with CRLF and lone CR rewritten to LF, and nothing else — git
  rewrites line endings on checkout, so calling that drift is an accusation no one can act on,
  while a reindent or a trailing space is a visible, revertible diff and moves the hash.
- **The IR digest is provenance** — what one run actually emitted. It *cannot* decide drift,
  because a migration may branch on live query results, so re-planning against a changed
  database can legitimately emit different operations. A mismatch there has three causes — the
  file changed, the database changed, the SDK changed — and only the first is drift. Reporting
  the other two as exit 4 is how operators learn to ignore exit 4.

So drift is decided on the source half only. Applied migrations are immutable (CLAUDE.md
invariant #6): a source-digest mismatch is exit code 4 and no flag repairs it. `migr resolve`
is the only repair path, and it appends history rows, never edits them.

Drift is decided in exactly one place, `history.stateOf`, against `Checksum.Source`. The package
exposes no `Equal` and no `Verify`, because a second drift check is how two answers about one
migration start to disagree, and a comparison written against the whole `Checksum` rather than its
source half is the exact mistake the split exists to prevent. The IR half is compared for one other
question: a resume refuses a migration that now emits differently from the run that stopped
(`ErrNotResumable`), because the recorded statement index names a statement in the list *that* run
emitted.
The `irVersion` envelope sits outside the hashed bytes — the hashable unit is the operations
array — so a version bump that reshapes no operation leaves every applied checksum untouched.
`migr1` is a fourth independent version line, alongside the framework version, the `irVersion`
and the protocol version; nothing couples them.

## The differ and fold: renames are confirmed, never inferred

Two packages read the IR against the schema snapshot model, and over a list the differ produced
they compose to the identity — `Forward(a, Diff(a, b)) == b`:

- [`internal/diff`](../../internal/diff/doc.go) reads two snapshots into the ordered operations
  that close the gap. It is pure and deterministic, returns no error, and fills every `from`
  payload, because it is the one producer that knows both states exactly — so a migration
  `migr diff` writes is reversible by derivation.
- [`internal/fold`](../../internal/fold/doc.go) folds operations back onto a snapshot. It exists
  as its own package so the differ's names-only availability model cannot grow into a
  projection, and so `internal/schema` never has to import `internal/ir`. The identity above is
  what judges both, since a per-operation hand-written expectation only says an operation
  matches itself.

The sharpest decision is renames. Two snapshots differing by a rename record exactly what two
differing by an unrelated drop-and-create record — there is no reading of the pair that is not
a guess, and acting on a wrong guess destroys the data a rename would have kept. So detection
and emission are two calls with a person between them:

```go
found := diff.Candidates(live, desired, confirmed)   // proposes, changes nothing
confirmed = ask(found)                               // internal/cli asks
ops, refused := diff.Diff(live, desired, confirmed)  // told, not asked
```

`Diff` takes the answer, not the asker, because invariant #8 forbids a planning path whose
output depends on anything but its arguments. An *unconfirmed* rename reaches the operations as
a drop and a create — safe, because invariant #7 makes both destructive and `migr up` refuses a
generated migration that destroys what the project has not permitted. It is also not what the
operator wanted, which is why confirmation exists. `Candidates` shows prose a person can check
against their own intent — "both are `string(255)`, neither accepts null, and neither has a
default" — rather than a similarity score.

The differ refuses rather than fails where the operation set cannot express a fact: a column
type whose certainty is a guess, an engine-SQL default, a check or foreign key the engine names
nothing, an index carrying `Unique`, an `Unrepresented` marker. A refusal never leaves a
dependent operation behind — a refused `create_table` takes that table's indexes and keys with
it. Diffing two different engines proposes replacing every view and every check, because a view
body and a check expression are engine text and nothing here can know that an expanded column
list and a `SELECT *` are the same query.

## Where it lives

- [`internal/ir`](../../internal/ir/doc.go) — operations, the versioned envelope, `Marshal`,
  `Reverse`/`ReverseAll`, `Since`, destructiveness
- [`internal/schema`](../../internal/schema/doc.go) — logical types, the snapshot model,
  certainty and unrepresentable markers
- [`internal/checksum`](../../internal/checksum/doc.go) — the `migr1` two-half digest
- [`internal/diff`](../../internal/diff/doc.go) and [`internal/fold`](../../internal/fold/doc.go)
  — snapshot↔IR, the identity, confirmed renames
- [`internal/runtime`](../../internal/runtime/doc.go) — how SDKs emit IR over the protocol
- [`docs/ir.md`](../ir.md) — the normative wire reference; [`docs/protocol.md`](../protocol.md)
  — the runtime protocol
