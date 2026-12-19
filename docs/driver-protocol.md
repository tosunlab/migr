# migr Driver Plugin Protocol — `protocolVersion` 1

How the engine and a database driver talk when the driver is not compiled in. The engine is the Go
binary `migr`; the driver is a program in its own module, started as a subprocess. This document
specifies the conversation between them, completely enough to write a driver plugin from.

It is the driver-side counterpart of [`protocol.md`](protocol.md), which specifies the *language
runtime* protocol. The two share a transport and a framing and nothing else: a runtime executes a
migration's own code, while a plugin *is* a database driver — it compiles the Operation IR, opens
sessions, runs statements, reads history and streams a replication log. The reference implementation
is `internal/driver/wire` (the codec and framing), `internal/driver/serve` (the plugin side) and
`internal/driver/plugin` (the host side).

## 1. Scope

### 1.1 What this document specifies

The transport and its framing, the session lifecycle and its handshake, every method in both
directions with its parameters and result, the opaque handles a plugin allocates, how a transaction
is driven across the wire, the callbacks a plugin makes back to the host, cancellation, the error
codes and the error registry, and how each Go value is encoded.

### 1.2 What it deliberately does not specify

- **What an operation means.** The operations carried as `op` are the Operation IR, specified in
  [`ir.md`](ir.md). This document carries them; it does not define them.
- **What a statement compiles to.** Translating an operation into engine SQL is the plugin's whole
  job. No engine SQL is defined here.
- **What a driver must support.** Which operations a driver performs, and at what lock cost, is the
  capability model's ([CLAUDE.md §4.2](../CLAUDE.md)). This document carries verdicts; it does not
  decide them.
- **How a plugin is found.** Resolving `plugin` to a binary — a path against the project directory,
  or a bare name on `$MIGR_DRIVER_PATH` and then `PATH` — is the host's, and is described in
  [§11](#11-the-process) only as far as what the process may assume once running.

### 1.3 Two spellings

- **The JSON-RPC envelope is its own**: `jsonrpc`, `id`, `method`, `params`, `result`, `error`,
  `code`, `message`, `data`, never renamed.
- **A payload keeps its own specification's spelling.** The operations under `op` are snake_case
  because [`ir.md`](ir.md) says so, and are decoded and re-encoded through the IR's own canonical
  codec so that what crosses the wire is byte for byte what a checksum covers. A schema snapshot
  likewise keeps its own canonical form.

---

## 2. Transport and framing

The framing is identical to [`protocol.md` §2](protocol.md#2-transport-and-framing).

| Stream | Direction | Carries |
|---|---|---|
| the plugin's **stdin** | host → plugin | protocol messages, one per line |
| the plugin's **stdout** | plugin → host | protocol messages, one per line |
| the plugin's **stderr** | plugin → host | log text, forwarded to the host's logger, never parsed |

- Each message is one JSON-RPC 2.0 object, UTF-8, followed by one `\n`. No message contains a raw
  newline, no byte-order mark appears on either stream, and a trailing `\r` is stripped on input and
  never emitted. An empty line is ignored.
- A reader accepts lines up to **16 MiB** and refuses a longer one at the budget rather than after a
  newline that may never arrive; that ends the session. Neither side writes a line over the budget: a
  writer refuses one, and the plugin refuses a **result** that would exceed it with an ordinary driver
  error (`-32000`) naming the method and size, so an over-large reply fails that one call rather than
  poisoning the session. A migration that needs more must read fewer or smaller values per call.
- **stdout carries protocol and nothing else.** A plugin whose language prints to stdout corrupts
  the channel; everything else it has to say goes to stderr, which the host forwards verbatim.
- `id` is an integer. Each side numbers its own requests from 1, and a response is matched to the
  request travelling the other way on the same stream. An implementation that keeps one table of
  pending requests for both directions will mismatch responses.
- Both sides may have a request in flight at once, and a plugin **must keep reading while a request
  of its own is open** — a [`Shadower.Cutover`](#the-shadow-table-methods-shadower) blocks on a
  [`host.CatchUp`](#hostcatchup) answer, so a reader that stopped would deadlock.
- A line that cannot be framed ends the session after one best-effort `{"id":null,...}` parse error,
  with no attempt to recover and read the next one.

---

## 3. The session

### 3.1 Lifecycle

```
spawn ──▶ initialize ──▶ [ Driver.* | Conn.* | Store.* | Stream.* ]* ──▶ shutdown ──▶ exit
```

`initialize` is the first message and no other request may precede it. After `shutdown` is answered,
the host closes the plugin's stdin; the end of file ends the plugin, which exits 0. End of file on
stdin ends the plugin at any time ([§11](#11-the-process)).

### `initialize`

Host → plugin. The handshake. The host offers the protocol versions it speaks and the driver options
resolved out of `migr.yaml`; the plugin builds its real driver from them and reports what it is.

```json
{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersions":[1],"options":{"Schema":"","HistoryTable":"migr_migrations","SeedTable":"migr_seeds","LockStrategy":"","LockWait":30000000000,"StatementLockWait":3000000000,"Replicas":null,"Dir":"/srv/app"}}}
```

```json
{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"name":"cockroach","interfaces":["Lexer","ChunkCompiler"],"lexicon":{"EscapeStrings":true,"HashComments":false,"Backticks":false,"DollarQuotes":true}}}
```

| Member | Meaning |
|---|---|
| `protocolVersions` | every version of this protocol the host speaks, ascending; never empty. |
| `options` | the `driver.Options` the driver's constructor is called with, as [§13.9](#139-driver-options) encodes them. |
| `protocolVersion` | the one version the plugin chose; binding for the rest of the session. |
| `name` | the driver's registered name, as `caps.Driver()` and every refusal it gives will spell it. The host serves `Driver.Name()` from this. |
| `interfaces` | the driver-level optional interfaces the driver implements, by unqualified Go name: any of `Lexer`, `Scratcher`, `ChunkCompiler`. |
| `lexicon` | the dialect `driver.LexiconOf` reports for the driver, which the host serves from memory. |

`options` carries camelCase-free Go field names because it is a `driver.Options` encoded directly;
`plugin` and `plugin_args` are not among them, since a plugin does not start another plugin.

A plugin that supports none of the offered protocol versions fails the call, naming what it speaks.

### `shutdown`

Host → plugin. Asks the plugin to stop. The plugin answers `{}`; the host then closes the plugin's
stdin, and the end of file exits it 0. A plugin need not exit on the `shutdown` reply itself.

```json
{"jsonrpc":"2.0","id":9,"method":"shutdown","params":{}}
```

```json
{"jsonrpc":"2.0","id":9,"result":{}}
```

---

## 4. Host → plugin: the driver

These need no session.

### `Driver.Compile`

Compiles one operation to statements, without a database.

```json
{"jsonrpc":"2.0","id":2,"method":"Driver.Compile","params":{"op":{"op":"drop_table","table":"users"}}}
```

```json
{"jsonrpc":"2.0","id":2,"result":{"statements":[{"SQL":"DROP TABLE \"users\"","NoTransaction":false,"Unblocking":false}]}}
```

An operation the driver emulates against a database rather than compiles fails with the
`NeedsSessionError` the registry carries ([§9](#9-errors)); the host then opens a session and calls
[`Expander.Expand`](#the-optional-methods). An operation the driver cannot perform fails with
`UnsupportedError`.

### `Driver.Open`

Opens a session and reports everything that session answers without further I/O, so the host serves
all of it from memory.

```json
{"jsonrpc":"2.0","id":3,"method":"Driver.Open","params":{"dsn":"postgres://migr@db/app"}}
```

```json
{"jsonrpc":"2.0","id":3,"result":{"conn":"c1","serverVersion":"17.2","catalog":"app","capabilities":{"Driver":"cockroach","Server":"17.2","TransactionalDDL":true,"Capture":{"Permitted":true}},"interfaces":["Expander","Chunker","Shadower"],"stores":{"history":["Checkpointer","Releaser","Shadows"],"seeds":["Checkpointer","Releaser","Shadows"]}}}
```

| Member | Meaning |
|---|---|
| `conn` | the opaque handle every later session call carries ([§6](#6-handles)). |
| `serverVersion` | what `Conn.ServerVersion` reports, served from memory. |
| `catalog` | the database `Cataloged.Catalog` names, present only where the session implements it. |
| `capabilities` | the `capability.Facts` the session's capability set holds — its driver, server, whether DDL is transactional, and whether the server permits log-based capture. A per-operation verdict is resolved later with [`Set.Resolve`](#the-required-methods). |
| `interfaces` | the session-level optional interfaces this session implements, by unqualified Go name: any of `Expander`, `Assessor`, `Rewriter`, `Chunker`, `Repairer`, `InvalidIndexReader`, `Sizer`, `LagReader`, `CaptureKeeper`, `Cataloged`, `Shadower`. |
| `stores.history`, `stores.seeds` | the optional interfaces each of the session's two history stores implements, by unqualified Go name: any of `Checkpointer`, `Releaser`, `Shadows`. |

The host answers `driver.As[T]` for every optional interface from `interfaces` and `stores`, so a
plugin's optional interfaces are detected exactly as an in-process driver's are.

### `Driver.Capture`

Opens a change stream on a connection of its own, and reports where it began reading.

```json
{"jsonrpc":"2.0","id":4,"method":"Driver.Capture","params":{"dsn":"postgres://migr@db/app","request":{"Name":"migr_users_20260101","Schema":"public","Tables":["users"],"From":""}}}
```

```json
{"jsonrpc":"2.0","id":4,"result":{"stream":"s1","start":"0/16B3C50"}}
```

`start` is what [`Stream.Start`](#the-change-stream) reports, served from memory. A driver that reads
no replication log fails with `capture.ErrUnsupported`.

### `Scratcher.ScratchDSN`, `ChunkCompiler.CompileChunk`

Served only where `initialize` reported the interface. `Scratcher.ScratchDSN {dir}` → `{dsn}` names a
throwaway database inside a directory. `ChunkCompiler.CompileChunk {op, key}` → `{statements}` renders
one chunk of a data operation, with no session.

---

## 5. Host → plugin: a session

Every method here carries `conn`, and carries `tx` while a transaction is open on that session
([§7](#7-transactions)). A method served only where its interface was reported is marked *(optional)*.

### The required methods

| Method | Params (besides `conn`, `tx`) | Result |
|---|---|---|
| `Conn.Exec` | `statement` | `{}` |
| `Conn.Query` | `query` | `{rows}` |
| `Conn.Perform` | `query` | `{rowsAffected}` |
| `Conn.Introspect` | — | `{snapshot}` |
| `Conn.Lock` | *(no `tx`)* | `{lock}` |
| `Conn.Unlock` | `lock` *(no `conn`)* | `{}` |
| `Conn.Begin` | *(no `tx`)* | `{tx}` |
| `Conn.End` | `tx`, `commit` *(no `conn`)* | `{}`, or the transaction's error |
| `Conn.Close` | *(no `tx`)* | `{}` |
| `Set.Resolve` | `op` | `{verdict}` |

```json
{"jsonrpc":"2.0","id":5,"method":"Conn.Exec","params":{"conn":"c1","tx":"t1","statement":{"SQL":"ALTER TABLE \"users\" ADD COLUMN \"email\" text","NoTransaction":false,"Unblocking":false}}}
```

`Conn.Query` runs a read the server enforces read-only; a statement that could write fails with
`driver.ErrNotReadOnly`. `Conn.Exec` that gives up waiting for a lock fails with
`driver.ErrStatementLockTimeout`, and `Conn.Lock` that gives up fails with the `LockBusyError` the
registry carries.

`Set.Resolve` answers the capability verdict for one whole operation, which is how a payload-dependent
verdict (MySQL's `alter_column` depends on the column's type) reaches the host. The host caches each
verdict against its operation, so a repeated resolve costs no second call.

### The optional methods

| Method | Params (besides `conn`, `tx`) | Result |
|---|---|---|
| `Expander.Expand` | `op` | `{statements}` |
| `Assessor.Assess` | `op`, `verdict` | `{verdict}` |
| `Rewriter.Rewrite` | `op` *(no `tx`)* | `{rewrite, ok}` |
| `Chunker.Chunk` | `slice` | `{sliced}` |
| `Repairer.Repair` | `op`, `statement`, `when`, `cause` | `{repaired}` |
| `InvalidIndexReader.InvalidIndexes` | — | `{indexes}` |
| `Sizer.TableSize` | `table` | `{size, ok}` |
| `LagReader.ReplicaLag` | — | `{lags}` |
| `CaptureKeeper.CaptureResources` | — | `{resources}` |
| `CaptureKeeper.ReleaseCapture` | `name` | `{}` |

### The shadow-table methods *(Shadower)*

| Method | Params (besides `conn`, `tx`) | Result |
|---|---|---|
| `Shadower.Shadows` | `op` *(no `tx`)* | `{}` or the reason |
| `Shadower.Admits` | `shadow` | `{}` or the reason |
| `Shadower.CreateShadow` | `shadow` | `{statements}` |
| `Shadower.CopyChunk` | `shadow`, `after`, `rows` | `{sliced}` |
| `Shadower.ApplyChanges` | `shadow`, `changes` | `{}` |
| `Shadower.Cutover` | `shadow`, `catchUp` | `{}` |
| `Shadower.DropShadow` | `shadow` *(no `tx`)* | `{statements}` |
| `Shadower.DropRetired` | `shadow` *(no `tx`)* | `{statements}` |

### The history stores

Each store method carries `conn` and a `store` naming which of the session's two stores it acts on —
`"history"` or `"seeds"` — and carries `tx` where it writes inside a transaction.

| Method | Params (besides `conn`, `store`, `tx`) | Result |
|---|---|---|
| `Store.Ensure` | — | `{}` |
| `Store.Record` | `record` | `{}` |
| `Store.List` | — | `{records}` |
| `Store.Latest` | — | `{record, exists}` |
| `Store.MarkFailed` | `record`, `cause` | `{}` |
| `Store.MarkDirty` | `record`, `lastStatement`, `cause` | `{}` |
| `Store.MarkResolved` | `record`, `reason` | `{}` |
| `Checkpointer.SaveCheckpoint` | `checkpoint` | `{}` |
| `Checkpointer.Checkpoints` | — | `{checkpoints}` |
| `Checkpointer.ClearCheckpoint` | `version`, `direction` | `{}` |
| `Releaser.RecordRelease` | `release` | `{}` |
| `Releaser.Releases` | — | `{releases}` |
| `Shadows.BeginShadow` | `state` | `{}` |
| `Shadows.SaveShadow` | `state` | `{}` |
| `Shadows.ConfirmShadow` | `version` | `{}` |
| `Shadows.ShadowStates` | — | `{states}` |
| `Shadows.ClearShadow` | `version` | `{}` |

`Store.Latest` on a database with no history table fails with `history.ErrNoTable`; a row this build
cannot read back fails with the `CorruptError` the registry carries; a record missing a field fails
with `IncompleteError`.

### The change stream

| Method | Params | Result |
|---|---|---|
| `Stream.Next` | `stream` | `{batch}` |
| `Stream.Acknowledge` | `stream`, `through` | `{}` |
| `Stream.Close` | `stream` | `{}` |
| `Stream.Drop` | `stream` | `{}` |

`Stream.Start` is not a method: its position is returned by [`Driver.Capture`](#drivercapture) and
served from memory.

---

## 6. Handles

A plugin allocates an opaque string for each session (`conn`), transaction (`tx`), migration-lock
release (`lock`) and change stream (`stream`). The host treats each as opaque and never parses it; it
carries the handle back on every call that acts on that resource. A handle is unique for the plugin's
life and carries a per-process prefix, so a handle issued by one process can never address a resource
in a later one started in its place. A call naming a handle the plugin does not hold fails;
`Conn.Unlock`, `Stream.Close` and `Stream.Drop` treat an already-released handle as success, since
releasing twice is not a failure.

---

## 7. Transactions

`Conn.Transact(work)` is driven across the wire as three steps, because `work` is the engine's code
and runs host-side:

1. The host calls **`Conn.Begin {conn}`** → `{tx}`. The plugin runs the real `Transact` on a
   goroutine whose `work` publishes nothing and **parks**, holding the transaction open; `Begin`
   returns once the transaction is open. A transaction that could not be opened fails `Begin`.
3. The host runs its own `work`, making any number of session or store calls that each carry the
   `tx`. A session is one pinned connection with at most one transaction open, so the plugin runs
   these calls on that session and they run inside it; the `tx` travels for protocol symmetry and so a
   plugin that multiplexed one connection could route on it. The reference plugin does not read it on
   these calls, only on `Conn.End`.
3. The host calls **`Conn.End {tx, commit}`**, with `commit` true exactly when `work` returned nil.
   The plugin unparks `work` — which returns nil to commit, or a sentinel to roll back — waits for
   the real `Transact` to return, and answers `End` with whatever it returned (a commit failure, a
   rollback failure, or `{}`). A rollback that `work`'s own error caused does not surface that error
   through `End`; the host already holds it.

The host answers the engine's `Transact` by joining `work`'s error (if any) with `End`'s. While a
transaction is open, the plugin keeps serving — a `Shadower.Cutover` runs inside the transaction its
record is written in and still answers [`host.CatchUp`](#hostcatchup) from the same reader.

---

## 8. Plugin → host: the callbacks

`host.*` is reserved to this direction. A plugin sends one only while a request of its own is open.

### `host.CatchUp`

Sent by a plugin while a [`Shadower.Cutover`](#the-shadow-table-methods-shadower) is open: it asks the host to apply
every change the log holds up to now, under the cutover's brief lock. `catchUp` is the opaque id the
host passed in the `Cutover` call.

```json
{"jsonrpc":"2.0","id":1,"method":"host.CatchUp","params":{"catchUp":"cb1"}}
```

```json
{"jsonrpc":"2.0","id":1,"result":{}}
```

The host runs the engine's catch-up — which reads the stream and writes the caught-up changes back
through the same session's `Shadower.ApplyChanges`, all while the `Cutover` request is still open —
and answers. A failure answers with the catch-up's error.

### `host.log`

A structured log line, a notification with no id. `level` is `debug`, `info`, `warn` or `error`;
every value in `fields` is a string. A plugin may instead write to stderr, which the host forwards.
Either way the host logs at most the first 4096 bytes of a message or stderr line, cut on a UTF-8
character boundary, followed by a count of the bytes it left out; it never buffers the rest.

---

## 9. Errors

A failure is a JSON-RPC error. `code` is a reserved JSON-RPC code or `-32000` for a driver error, and
`-32030` for a canceled request. `data`, on a driver error, carries everything the host needs to
rebuild the error so `errors.Is` and `errors.As` answer across the boundary as they did in the plugin:

```json
{"code":-32000,"message":"cockroach does not support create_sequence: this engine has no stand-alone sequence","data":{"message":"cockroach does not support create_sequence: this engine has no stand-alone sequence","is":["ErrUnsupported"],"as":[{"type":"UnsupportedError","fields":{"driver":"cockroach","kind":"create_sequence","reason":"this engine has no stand-alone sequence"}}]}}
```

- `message` is the plugin's `err.Error()`, unchanged; the host rebuilds an error whose `Error()`
  returns it.
- `is` names each registry sentinel the error matched; the host wraps them so `errors.Is` finds them.
- `as` names each registry typed error the error carried, with its own fields; the host reconstructs
  the real Go value so `errors.As` populates it.
- `next`, where present, is the remedy attached to the error, which the host restores.

A host error passed to a plugin — `Repairer.Repair`'s `cause`, `Store.MarkFailed`'s and
`Store.MarkDirty`'s `cause` — uses the same encoding.

### The registry

Every sentinel the engine tests across this boundary:

`driver.ErrUnsupported`, `driver.ErrNotReadOnly`, `driver.ErrNeedsSession`, `driver.ErrLockTimeout`,
`driver.ErrStatementLockTimeout`, `driver.ErrNoDatabase`, `history.ErrNoTable`, `history.ErrCorrupt`,
`history.ErrIncomplete`, `capture.ErrUnsupported`, `ir.ErrIrreversible`.

Every typed error, carried with its fields: `driver.UnsupportedError`, `driver.NeedsSessionError`,
`driver.LockBusyError` (holder and cause included), `history.CorruptError`, `history.IncompleteError`.

### The codes

| Code | When |
|---|---|
| `-32700` | a line could not be framed |
| `-32600` | a message is not a valid request |
| `-32601` | the method is not one this version defines |
| `-32602` | the params are the wrong shape |
| `-32603` | an internal failure with no better description |
| `-32000` | a driver error, with the registry encoding in `data` |
| `-32030` | the request was canceled because the other side asked |

---

## 10. Cancellation

Either side may send `$/cancel`, a notification naming a request it previously made. The receiver
stops as soon as it can and answers the named request with `-32030`. The host sends it when the
context of an in-flight call ends; a plugin sends it for a `host.CatchUp` it abandons.

After the host sends `$/cancel`, it waits a short grace for the reply and then kills the plugin's
process group; a canceled call whose reply turns out to be a success releases what it created (a
transaction, a lock, a session or a stream), so a cancel racing a success leaks nothing. A plugin that
dies mid-call makes the host fail that call with an error naming the plugin, quoting its last stderr,
and saying what to do — the host does not hang waiting for a response that will never come. The host
runs a call it makes without a context of its own (`Driver.Compile`, `Set.Resolve`, `Rewriter.Rewrite`,
`Shadower.Shadows`, `Scratcher.ScratchDSN`) under a context it cancels when the command ends, so an
interrupt reaches those too.

---

## 11. The process

What a plugin may assume once running:

- stdin, stdout and stderr are pipes, connected as [§2](#2-transport-and-framing) describes.
- The working directory is the project root — the directory holding `migr.yaml` — which is
  `driver.Options.Dir`. A relative file in a DSN is resolved against it.
- The environment is the host's own. No secret is passed on the command line; the DSN arrives in
  `Driver.Open`.
- **End of file on stdin ends the plugin.** It means the host is gone, and it is the one case the
  host's process-group kill cannot reach.

The host starts the plugin in a process group of its own. A plugin lives as long as the host's proxy —
one process per plugin for a command, not one per session — and the host ends its group when the
command ends and on a failed handshake. A plugin that forked a helper therefore cannot leave one
behind, and no plugin outlives the `migr` invocation that started it.

---

## 12. Versioning and stability

`protocolVersion` 1 covers the framing, the set of methods and their names, every parameter and
result member with its spelling, the handle model, the transaction protocol, the callbacks, the error
codes and the registry, and the value encodings. A breaking change bumps the version, updates this
document, and updates the conformance run. Adding a method, an optional parameter, a result member, a
registry sentinel or a reported optional interface is not breaking: a host that does not know a method
answers `-32601`, and one that does not know a member ignores it.

---

## 13. Value encodings

Most values cross the wire as the Go type's own JSON. The ones that need a data-transfer type are
here; each round-trips through the shared codec in `internal/driver/wire`.

### 13.1 Operations and snapshots

An `op` is one Operation IR document in the IR's own canonical form ([`ir.md`](ir.md)); an operation
list is the array of them. A `snapshot` is a schema snapshot in its own canonical form. Both are
carried as embedded JSON and are decoded and re-encoded canonically, so a checksum covers what
crosses.

### 13.2 Statements, queries and rows

`driver.Statement` is `{"SQL","NoTransaction","Unblocking"}`; `driver.Query` is `{"SQL","Args"}` with
textual, positional args; `driver.Rows` is `{"Columns","Values"}`, where every value is a string or
`null`.

A value a driver may carry raw, possibly non-UTF-8 bytes in — a row value, a query argument, a chunk
or capture cursor — crosses as a plain JSON string where its bytes are valid UTF-8 and as a
`{"b64": "<base64>"}` object where they are not, so a `latin1` or binary value is not mangled into
U+FFFD by the wire's own JSON. This covers `driver.Query`'s `Args`, `driver.Rows`' `Values`, a
`sliced`'s `Last`, a `slice`'s and `shadow`'s key, a copy chunk's `after`, and a `capture.Change`'s
`Row`.

### 13.3 Verdicts

A capability verdict is encoded in full, including the fields `capability.Verdict` keeps unexported,
so a lowered or referencing verdict survives:

```json
{"support":"native","lock_impact":"table_rewrite","lowest":"lock_free","condition":"the table is empty"}
```

`support` is `native`, `emulated` or `unsupported`; `strategy` is present for an emulation and `reason`
for a refusal; `lock_impact` is the cost, and `lowest` with `condition` is the cheaper cost under a
stated condition; `referenced` is what the operation costs the tables it locks besides its own. The
host rebuilds the verdict through the same constructors that set those fields.

### 13.4 History records

A record carries its checksum as the text a history row stores (`migr1:<source>:<ir>`), its times as
RFC 3339 and its durations as nanoseconds:

```json
{"batch":3,"ordinal":1,"version":"20260101T090000","name":"add_users","direction":"up","outcome":"applied","checksum":"migr1:…:…","applied_at":"2026-01-01T09:00:00Z","duration_ns":5000000,"driver":"cockroach","runtime":"sql","engine_version":"0.1.0","ir_version":4}
```

### 13.5 Checkpoints, releases and shadow states

`history.Checkpoint`, `history.Release` and `history.ShadowState` cross as their own JSON; a release's
`recorded_at` and a shadow state's `updated_at` are times, and a shadow state's `behind` is a duration
in nanoseconds. A `slice`'s and `shadow`'s key and a `sliced`'s `Last` carry their values as
[§13.2](#132-statements-queries-and-rows) describes, so a binary key survives.

### 13.6 Chunks and shadows

A `slice` is `{op, key, after, rows}` with the operation in canonical form; a `shadow` is
`{table, shadow, retired, key, ops}` with its operations in canonical form; a `sliced` is
`{Written, Last, Done}`.

### 13.7 Capture requests, batches and changes

`capture.Request`, `capture.Batch` and `capture.Change` cross as their own JSON; a batch's `behind` is
a duration in nanoseconds, and a change's recursive `From` carries the key a partial update moved a
row from. A change's `Row` values carry their bytes as
[§13.2](#132-statements-queries-and-rows) describes, so a binary or `latin1` column survives replay.

### 13.8 Lags

A `lag` is `{replica, behind_ns, err}`, where `err` is the encoded reason ([§9](#9-errors)) the lag
could not be read, and is absent where it was.

### 13.9 Driver options

`driver.Options` crosses as its own JSON, with its durations as nanoseconds. `Plugin` and `PluginArgs`
are not sent: a plugin does not start another plugin.
