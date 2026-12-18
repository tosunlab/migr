---
title: Driver plugins
---

# Driver plugins

A driver that is not compiled into `migr` runs as a **plugin**: a program of its own that migr starts
as a subprocess and talks to over the [driver plugin protocol](../driver-protocol.md). A plugin can
support an engine this repository does not (CockroachDB, SQL Server, ClickHouse…), live in its own
repository, and be released on its own schedule. It is held to the same two conformance suites as
the drivers that ship with migr.

## Using a plugin

```yaml
databases:
  default:
    driver: plugin
    plugin: ./bin/migr-driver-cockroach     # the plugin binary
    plugin_args: ["--verbose"]              # optional
    dsn: ${DATABASE_URL}
```

- `plugin` is required with `driver: plugin`, and refused with any other driver.
- A path is read against the directory holding `migr.yaml`, as `dsn` is for SQLite.
- A bare name (no path separator), such as `migr-driver-cockroach`, is searched for in the
  directories `$MIGR_DRIVER_PATH` lists (separated as `PATH` is), then on `PATH`.
- On Windows a name or path written without an extension also finds the `.exe` beside it, so one
  `migr.yaml` works on every platform. A file counts as runnable there only if `PATHEXT` lists its
  extension.
- migr starts the plugin in the project directory, with its own environment, and stops it when the
  command ends. What the plugin writes to stderr appears in migr's log.

Everything else behaves exactly as with a built-in driver: the plugin reports its engine's name
(which is what a `.sql` migration's raw statements are addressed to), its server version, and a
verdict and lock impact for every operation. `migr plan` shows them, and `safety.max_lock_impact`
gates on them.

If `plugin` names nothing migr can resolve to an executable — unset, a missing file, a non-executable
file, or a bare name on neither `$MIGR_DRIVER_PATH` nor `PATH` — migr exits **2** (a configuration
error) naming the path it tried. If the binary resolves but will not run or complete its handshake,
migr exits **1** (the world is not ready) naming the plugin and quoting its last stderr. If it dies
during a command, that command fails naming the plugin, and the migration's history says how far it
got, as it would after any other interrupted run.

## Writing a plugin

A plugin is a Go module that imports only the public driver SDK,
[`github.com/tosunlab/migr/sdk/driver`](https://github.com/tosunlab/migr/tree/main/sdk/driver):

| Package | What it gives a driver |
|---|---|
| `sdk/driver/driver` | the `Driver` and `Conn` contracts, `Options`, and the optional interfaces |
| `sdk/driver/driver/serve` | `serve.Main(constructor)`, which turns a driver into a plugin binary |
| `sdk/driver/ir` | the Operation IR a driver compiles |
| `sdk/driver/schema` | the snapshot `Conn.Introspect` returns |
| `sdk/driver/capability` | verdicts and lock impact |
| `sdk/driver/history` | the history store contract |
| `sdk/driver/capture` | the change stream shadow-table migrations read |

The SDK holds the same contract the built-in drivers implement. It is generated from migr's own
packages, so it can't drift from what the engine expects. A driver implements `driver.Driver`, plus
whichever optional interfaces its engine supports (`Expander`, `Rewriter`, `Shadower`, …). The plugin
tells migr exactly which ones it has, and migr asks for nothing else.

The binary is one line:

```go
package main

import (
	"log"

	"example.com/migr-driver-cockroach/cockroach"
	"github.com/tosunlab/migr/sdk/driver/driver/serve"
)

func main() {
	if err := serve.Main(cockroach.New); err != nil {
		log.Fatal(err)
	}
}
```

`serve.Main` speaks the protocol on stdin and stdout, so a plugin must write nothing else to stdout.
Its logs belong on stderr.

The rules a built-in driver follows apply to a plugin unchanged ([CLAUDE.md §8](https://github.com/tosunlab/migr/blob/main/CLAUDE.md)):
declare every operation `Native`, `Emulated` or `Unsupported` with a reason, report the lock impact
the connected server version really has, run every DDL statement under a lock timeout, and record
history in the transaction that applies the migration.

## Testing a plugin

The suites the built-in drivers pass are importable from another module through
`github.com/tosunlab/migr/test/conformance/plugin`. They run against your **built binary**, over the
real subprocess, exactly as migr will use it:

```go
package cockroach_test

import (
	"testing"

	"github.com/tosunlab/migr/test/conformance/plugin"
)

func TestTheDriverConformanceSuite(t *testing.T) {
	plugin.Driver(t, plugin.Plugin{Binary: built(t), DSN: dsn})
}
```

```go
//go:build zerodowntime

func TestEveryOperationKeepsItsLockPromise(t *testing.T) {
	plugin.ZeroDowntime(t, plugin.Plugin{Binary: built(t), DSN: dsn},
		plugin.ZeroDowntimeOptions{Load: load{}, Prefix: "zd", Capture: true})
}
```

`built` is your own helper that `go build`s the plugin into `t.TempDir()`. `Load` is your engine's
spelling of the client workload the zero-downtime suite runs while each operation executes: a point
read, a point write, a seed, and so on (`zerodowntime.Load`). That is the one place a test
writes engine SQL. Set `Capture` when your engine can stream its replication log, which runs the
shadow-table cases.

The test needs migr's root module, so require it in your `go.mod` for tests. The plugin's own code
keeps importing only the SDK.

## The reference plugin

[`plugins/sqlite`](https://github.com/tosunlab/migr/tree/main/plugins/sqlite) is a complete plugin in
its own module: migr's SQLite driver, served through the SDK. Its tests are the ones above, passing
both suites unmodified through the subprocess. Copy its layout to start a new plugin.
