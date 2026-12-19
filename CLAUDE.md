# CLAUDE.md

Guidance for agents and humans working in this repository. Rationale and history live in `docs/`
and in git log; this file holds only what you need before changing code. Section numbers are cited
from code comments (`CLAUDE.md §9`), so keep them stable. The long-form reasoning behind §4 is the
design section of the docs site, starting at [docs/design/index.md](docs/design/index.md).

## 1. What migr is

A polyglot, database-agnostic migration framework. A migration says **what** changes
(`CreateTable("users")`) in Go, TypeScript, Python or SQL; a driver decides **how** for PostgreSQL 16/17,
MySQL 8.0, MariaDB 11.4 or SQLite. Three properties are the product, and every change must keep them:

- **Database independence**: migrations emit a neutral Operation IR; drivers compile it.
- **Language independence**: every SDK emits byte-identical IR for the same migration.
- **Safe on a live database**: bounded lock waits, per-operation lock-cost verdicts read from the
  connected server, automatic safer rewrites, and shadow-table online DDL fed from the replication
  log (MySQL/MariaDB binlog, PostgreSQL logical decoding), never triggers.

Work is tracked in GitHub issues (`gh issue list`). `TASKS.md` is a local, untracked file; do not
rely on it or edit it.

## 2. Stack

| Component | Choice |
|---|---|
| Engine + CLI | Go 1.26, module `github.com/tosunlab/migr`, binary `migr`, cobra |
| Drivers | `jackc/pgx/v5`, `go-sql-driver/mysql`, `modernc.org/sqlite` (pure Go, CGO off) |
| Log capture | `go-mysql-org/go-mysql` (mysql driver only), `jackc/pglogrepl` (postgres driver only) |
| Config | `migr.yaml` via `goccy/go-yaml`, `${VAR}` / `${VAR:-default}` expansion |
| Go SDK | separate module `sdk/go` (`github.com/tosunlab/migr/sdk/go`) |
| Driver SDK | separate module `sdk/driver`, **generated** from the internal tree by `tools/sdkgen`; never hand-edited |
| Driver plugins | subprocess drivers over `docs/driver-protocol.md`; reference plugin `plugins/sqlite` (own module, generated) |
| TS SDK | `sdk/typescript`, npm `@migr/sdk`, Node 24, esbuild load hook; major version = protocol version |
| Python SDK | separate module `sdk/python`, PyPI `migr`, Python ≥ 3.11, stdlib only, synchronous API |
| Docs site | VitePress over `docs/` in place |
| Release | goreleaser + cosign keyless; Homebrew cask, `@migr/cli` on npm, `ghcr.io/tosunlab/migr` images |

## 3. Layout

```
cmd/migr/            entrypoint; the ONLY package that names concrete drivers/runtimes; e2e tests
internal/
  cli/               commands; exit-code matrix in failure_test.go, failure goldens in testdata/
  config/            migr.yaml loading, env expansion, secret redaction
  ir/                versioned Operation IR: ops, JSON codec, validation, Reverse
  schema/            logical types + schema snapshot (certainty, unrepresentable markers)
  migration/         filename grammar, discovery, dependency ordering
  capability/        per-op verdicts (Native/Emulated/Unsupported) + lock impact
  plan/              IR -> compiled steps; deferred (emulated) steps marked, not compiled
  engine/            apply/rollback/resume, parts, retries, chunks, release gates, shadow tables
  history/           history store contract + reconciliation (applied/pending/missing/drifted/dirty/waiting/partial)
  checksum/          migr1:<source>:<ir> digests; drift is decided on the source half only
  validate/ rule/    migr validate checks; lint rules with error|warn|off severities
  diff/ fold/        snapshot -> IR (differ) and IR -> snapshot (fold); Forward(a, Diff(a,b)) == b
  capture/           change-stream contract for shadow tables (never imports driver)
  remedy/            the "next:" line every failure carries
  notify/ metrics/   webhooks (hold, cutover, failure) and the Prometheus endpoint a long run serves
  visual/            migr graph renderings (text, Mermaid, DOT)
  lint/              go/ast checks: comment rules, optional-interface assertions (use driver.As)
  selfexec/          the environment a test binary gives a copy of itself it runs as a child
  driver/            Driver/Conn contracts, registry, driver.As, drivertest (golden harness)
    postgres/ mysql/ sqlite/
    wire/ serve/     plugin protocol codec and the plugin-side server (copied into sdk/driver)
    plugin/          host proxy: a driver.Driver whose every call is an RPC to a plugin process
  runtime/           session/process/protocol/host + adapters golang/, node/ and python/
  source/            .sql parser, Go, TS and Python templates/writers
sdk/go/  sdk/typescript/  sdk/python/   the SDKs, each with its own copy of the IR and wire types
sdk/driver/          public driver SDK: generated copies of the driver closure (make sdk-generate)
plugins/sqlite/      reference driver plugin, its own module, generated from internal/driver/sqlite
tools/sdkgen/        the generator and the sync test holding sdk/driver and plugins/ to the tree
test/                golden/, conformance/{driver,runtime,zerodowntime,plugin}, docker-compose.yml
docs/                user docs + normative specs: ir.md, protocol.md, driver-protocol.md
examples/            four runnable projects, run in CI by make test-examples
npm/cli/  docker/    distribution packaging
actions/plan-comment/  GitHub Action: migr plan/validate --format markdown as one PR comment
```

## 4. Architecture

### 4.1 Operation IR

`internal/ir`, spec `docs/ir.md`, rationale [docs/design/ir.md](docs/design/ir.md). 29 kinds:
table, column, index, foreign key, unique, check, primary key and view add/drop/rename/alter,
`set_comment` (table and column comments, irVersion 4), stand-alone sequences
(`create_sequence`, `alter_sequence`, `drop_sequence`, irVersion 4), extensions (`create_extension`,
`drop_extension`, irVersion 4, PostgreSQL only), `raw` (driver-scoped SQL escape hatch),
and the data ops `data_copy`, `data_backfill`, `data_transform`.
Logical types only (`string(n)`, `text`, `bool`, `int16/32/64`, `float32/64`, `decimal(p,s)`,
`uuid`, `json`, `timestamp`, `timestamptz`, `date`, `time`, `binary`, `enum(...)`, `array(of)`); a
migration never names a native type. Destructive ops carry an optional `from` so they invert
exactly. The IR is versioned; a version is read per operation (`ir.Since(op)`), and a document
states the oldest version that carries it.

### 4.2 Driver contract

`internal/driver`, rationale [docs/design/drivers.md](docs/design/drivers.md) and
[docs/design/lock-impact.md](docs/design/lock-impact.md). `Driver` is pure (`Name`, `Compile`,
`Open`, `Capture`); everything needing a session is on `Conn` (`Exec`, `Query` read-only,
`Perform`, `Introspect`, `Lock`, `Transact(closure)`, `Capabilities`, `History`, `Seeds`,
`ServerVersion`). Optional interfaces: `Expander` (emulation compiled against the DB), `Rewriter` (safer sequences), `Assessor` (table-aware
lock cost), `Chunker`/`ChunkCompiler`, `Shadower`, `CaptureKeeper`, `Repairer`, `LagReader`,
`Scratcher` (a throwaway database with no server, for `validate --dev-url temp`).
`driver.ErrNeedsSession` means "I do this, but not without the database".
Detect an optional interface only with `driver.As[driver.X](v)`, never a type assertion (`internal/lint`
refuses one outside `internal/driver`): a plugin proxy implements every method and answers
`Declares` with the interfaces its plugin really has.

- A `Conn` is one pinned session, never a pool (advisory locks belong to a backend).
- Transactions are closures; the driver commits only on nil and refuses nesting.
- The migration lock is taken before the transaction; release with `context.WithoutCancel`.
- `Query` is read-only by server enforcement, never by keyword checks.
- Capabilities answer two axes per operation: support (Native / Emulated / Unsupported, with reason)
  and lock impact (`lock_free` < `brief_exclusive` < `long_exclusive` < `table_rewrite`; `unknown` is
  `raw`'s alone and ranks as worst). Verdicts are resolved from the server version at `Open`, are a
  safe upper bound, and are never silently degraded. Instant DDL is `brief_exclusive`, not lock-free.

### 4.3 Runtime protocol

`internal/runtime`, spec `docs/protocol.md`, which is normative. Line-delimited
JSON-RPC 2.0 over the child's stdin/stdout; stderr is log output. Engine -> runtime: `initialize`,
`migration.discover`, `migration.execute {id, direction, mode}`, `migration.validate`, `shutdown`.
Runtime -> engine: `host.schema.apply`, `host.db.query`, `host.db.exec`, `host.capability.get`,
`host.info`, `host.log`. Either side: `$/cancel`. Plan mode changes exactly one thing:
`host.db.exec` is recorded instead of executed. The mode belongs to each call, not the session. Go
migrations run through a generated runner in `.migr/go/<dir>`; there is no in-process path.

### 4.4 Engine behaviour you must preserve

Rationale: [docs/design/runs.md](docs/design/runs.md) and
[docs/design/shadow-tables.md](docs/design/shadow-tables.md).

- A migration runs as **parts**: consecutive transactional statements share one transaction; a
  `NoTransaction` statement runs bare. Every part but the last records a dirty row; the last records
  `applied`, inside its transaction.
- Emulated steps are expanded **as the run reaches them**, inside the migration's transaction.
- Lock waits (`driver.ErrStatementLockTimeout`) retry with backoff (`safety.lock_backoff`, doubling,
  jittered, `lock_retries`); transactional DDL reruns the migration, non-transactional DDL resumes at
  the statement that waited; a bare statement is never retried unless a `Repairer` repaired it.
- Data-only migrations run in keyed chunks with a checkpoint table, paced by `engine.Pacer` and
  held while a replica lags.
- Shadow-table migrations record stages (`copying`, `syncing`, `cut_over`); the stream opens before
  the copy; copy is insert-ignore, replay is upsert/delete by key; cutover waits for
  `migr cutover --confirm` unless `--unattended`.
- Phased steps (expand/backfill/swap/contract) run only under a later `--release` than their prior step.
- A missing `Down` is derived with `ir.ReverseAll`; derived inverses are checked against the live
  schema (`engine.Unrestorable`) before anything runs.

## 5. Commands

Every target covers every Go module (root, `sdk/go`, `sdk/driver`, `plugins/sqlite`), `sdk/typescript` and
`sdk/python` (root `go build ./...` skips the nested modules).

```bash
make build               # every module, emits bin/migr
make test                # untagged unit + golden tests, no Docker
make lint                # comment rules (internal/lint) + golangci-lint, every module
make check               # lint + test: the local gate
make test-integration    # tag integration; Docker compose: PG 16/17, MySQL 8.0, MariaDB 11.4
make test-conformance    # tag conformance; needs Node
make test-zerodowntime   # tag zerodowntime; every operation under load (slow; ZD_* vars narrow it)
make test-examples       # runs examples/ end to end
make golden-update       # regenerate goldens + generated lock tables; read the diff
make docs                # build the docs site; dead links and dead #anchors fail (GitHub-style slugs)
make tools fmt vet tidy clean release-check release-snapshot
```

SDK checks: `cd sdk/go && go test ./...`, `cd sdk/typescript && npm test`,
`python3 -m unittest discover -s sdk/python/tests -t sdk/python`.
`make sdk-generate` regenerates `sdk/driver` and `plugins/sqlite` after a change to a package they
copy; `tools/sdkgen`'s sync test fails until it is run.
Fixtures: `docker compose -f test/docker-compose.yml up -d` / `down -v`.

CLI: `init`, `create`, `up`, `down`, `status`, `plan`, `validate`, `diff`, `baseline`, `squash`,
`history`, `resolve`, `cutover`, `retire`, `seed {status,history,down,resolve}`, `graph`, `config`,
`version`.
Global flags: `--config`, `--database`, `--parallel`, `--json`, `-v/-vv`, `--lock-timeout`. A
`--database` naming a templated entry (`tenants:`) or `all` fans the command out once per database
(`internal/cli/fanout.go`); commands that write a file or edit one history refuse a group. `--json` switches both
streams to JSON.

**Exit codes:** `0` success · `1` runtime (the world is not ready) · `2` validation (the argument is
wrong) · `3` lock contention · `4` drift (checksum, or schema under `diff --check`) · `5` lock
impact over `safety.max_lock_impact` (`plan`/`validate --require-safe` only) · `6` waiting for a
cutover confirmation. Reports such as `status` exit 0 even when they find problems. Every command's
reachable codes are listed in `internal/cli/failure_test.go`; a new command or failure needs a row
there and a remedy.

## 6. Invariants (non-negotiable)

1. **Core never imports concrete implementations.** Only `cmd/migr` names a driver or runtime, via
   explicit `Register` calls (no `init()` self-registration). `internal/history` and
   `internal/capability` never import `internal/driver`. Enforced by depguard.
2. **Drivers never import one another.** Shared logic moves up into `internal/driver`.
3. **No raw SQL outside a driver package**, including tests above `internal/driver/<name>`.
   Operator-supplied `.sql` migrations are input, not composed SQL.
4. **A new IR operation is a five-part change in one PR:** the op + JSON round-trip test; `Compile`
   in every driver or an explicit `Unsupported` with reason; a golden file per driver; a reverse
   (or explicit irreversible marker); an entry in `docs/ir.md`.
5. **IR and protocol are versioned.** A breaking wire change bumps the version, updates the spec,
   and updates the conformance suites.
6. **Applied migrations are immutable.** Checksum drift is exit 4. Never auto-repair; `migr resolve`
   is the only repair path and it appends history rows, never edits them.
7. **Destructive operations are gated** (`drop_table`, `drop_column`, `drop_view`, narrowing
   `alter_column`, `raw`, `data_transform`): refused by `migr up` and reported by `migr validate`
   unless permitted per kind by `--allow-destructive` or `validation.allow_destructive`. Only the up
   half is judged; previews mark rather than refuse.
8. **Planning is deterministic.** No `time.Now`, no randomness, no map-order dependence in anything
   producing IR, plans or SQL. Inject clocks; sort keys.
9. **Errors:** wrap with `%w`; no `panic` outside `main`; every user-facing error names the migration
   and operation, why it failed, and what to do next (`internal/remedy`).
10. **Both directions, always.** `Down` may be authored, derived, or declared irreversible with a
    reason, never silently absent.
11. **Locks are always released**, with a deferred release and a stale-lock story.
12. **No DDL waits unbounded for a lock.** Every DDL statement runs under a lock timeout and retries
    with backoff.
13. **Lock impact is measured, not assumed.** Derive verdicts from the connected server's version;
    when unsure, report the pessimistic verdict. Under-reporting is worse than `Unsupported`.

## 7. Testing

- **Golden tests:** `internal/driver/drivertest`; one file per driver per operation under
  `test/golden/<driver>/`, refusals included. Statement headers are load-bearing; comparison is
  byte-exact. Only `drivertest` declares the `-update` flag.
- **Driver conformance** (`test/conformance/driver`): every driver passes unmodified; no skip hooks.
  Also the snapshot, diff and rename/projection suites.
- **Runtime conformance** (`test/conformance/runtime`): manifests every SDK must match byte for byte,
  in both directions and both modes.
- **Integration:** tag `integration`, live servers, up-then-down returns the introspected snapshot to
  its start. Lives in each driver package and in `cmd/migr` (the only place allowed to drive the
  whole stack).
- **Zero-downtime:** tag `zerodowntime`; each operation under concurrent load held to its declared
  lock verdict.
- **Tags name a requirement:** SQLite live tests are untagged (they need only `t.TempDir()`); tag a
  test only when it needs a daemon or a toolchain `make test` lacks.
- Each test case that writes history uses its own history table; the database remembers.
- A test that spawns a process kills it in `finally`/`defer`.

## 8. How to extend

**A driver:** create `internal/driver/<name>/` without changing core; implement `Driver` and `Conn`;
declare every operation `Native`, `Emulated(strategy)` or `Unsupported` with a reason, plus its lock
impact; implement the history store and a lock that dies with its session (or has a staleness rule);
add golden files for every operation; register it in `cmd/migr/drivers.go`; pass the driver
conformance and zero-downtime suites unmodified; add the engine to `test/docker-compose.yml` and CI;
add `docs/drivers/<name>.md` with its generated lock table.

**A driver outside this repository:** a plugin. Its own Go module imports only `sdk/driver`, exposes
its constructor through `serve.Main`, and is held to the same two suites from its own tests through
`test/conformance/plugin` (see `plugins/sqlite`, and `docs/drivers/plugins.md`). Users name it with
`driver: plugin` and `plugin: <path>`. A change to the plugin protocol bumps its version in
`docs/driver-protocol.md`.

**A language SDK:** create `sdk/<language>/` with the migration contract (up, optional down or
irreversible reason, declared dependencies), a schema builder that mirrors the IR one to one
(idiomatic syntax, identical semantics), its own copies of the IR and wire types held to
`docs/ir.md` and `docs/protocol.md` by spec tests, and the three test helpers (capture IR, the undo
answer, a throwaway project driving the real binary). Add the adapter in `internal/runtime/<language>/`
(`Discover` opens no process; `Command` asks the toolchain), the template in
`internal/source/<language>/`, rows in `templates` and `extensions` in `internal/cli/create.go`,
registration in `cmd/migr/runtimes.go`, and pass the runtime conformance suite byte for byte.

## 9. Conventions

- **Migration files:** `<YYYYMMDDThhmmss>_<snake_case>.<ext>`; the timestamp is a real UTC instant
  and the version. Discovery is flat and strict: unknown files fail the command (dotfiles exempt).
  Declared dependencies overlay a stable topological sort with the timestamp as tiebreak.
- `.sql` markers: `-- migr:up`, `-- migr:down`, `-- migr:irreversible: <reason>`,
  `-- migr:no-transaction` (on the line above one statement).
- **Packages:** short, lowercase, singular; no `util`/`common`. Interfaces live in the consuming package.
- **Comments (enforced by `internal/lint` for Go, `sdk/typescript/lint/comments.ts` for the SDK and
  `npm/cli`):** no comments inside function bodies (extract a named function instead); doc comments
  on funcs, types and fields are one line starting with the identifier. Multi-line context goes in
  `doc.go`, a TypeScript file's header block, or `docs/`. Exceptions: `//go:`, `// Deprecated:`,
  `//nolint:<linter> // reason`, `// @ts-expect-error <reason>` and `// prettier-ignore`.
- Stdlib `runtime` is imported as `stdruntime`.
- TypeScript imports end in `.ts`; `erasableSyntaxOnly` stays on.
- **Commits:** conventional commits (`feat:`, `fix:`, `docs:`, `refactor:`, `test:`, `chore:`),
  scoped where useful: `fix(driver/sqlite): ...`.

## 10. Definition of done

- `make check` is clean.
- Conformance and integration suites pass for every driver and SDK the change touches.
- New operations have both directions and a golden file per driver.
- `docs/ir.md` / `docs/protocol.md` / user docs updated when a contract or user-visible behaviour changed.
- The GitHub issue is referenced in the commit or PR.

## 11. Working notes

- When an engine difference appears, extend the capability system; never branch on driver name in
  the engine.
- Prefer an honest `Unsupported` over a clever emulation.
- Zero-downtime is a correctness property: "blocks writes for 400 ms under load" is a bug of the same
  severity as wrong SQL. Invariants #12 and #13 apply to every new DDL path.
- Rollback correctness is the framework's credibility. When in doubt, fail early, hold the lock, and
  refuse the ambiguous operation.
