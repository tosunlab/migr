package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	stdruntime "runtime"
	"testing"

	"github.com/tosunlab/migr/internal/schema"
)

// The whole stack against SQLite through an external driver plugin, untagged for the reason the
// in-process SQLite round trip is: the engine needs no daemon, only a built binary and a t.TempDir().
//
// It proves issue #50 end to end from the CLI: `driver: plugin` with `plugin: <binary>` starts the
// subprocess, applies the same migrations the in-process suite applies, and rolls them back, the
// neutral snapshot returning to where it started. The migrations and the probes are shared with
// e2e_sqlite_test.go, so this and the in-process run differ only in which driver the CLI loads.

func TestTheWholeStackAppliesAndRollsBackThroughThePlugin(t *testing.T) {
	bin := buildSQLitePluginBinary(t)
	config, database := pluginProject(t, bin)

	before := sqliteDigestOf(t, database, sqliteHistoryTable)

	if err := migr(t, config, "up"); err != nil {
		t.Fatalf("up: %v", err)
	}

	applied := sqliteDigestOf(t, database, sqliteHistoryTable)
	if applied == before {
		t.Fatal("up through the plugin left the schema as it found it")
	}

	if got := sqliteApplied(sqliteRecorded(t, database), "up"); got != len(sqliteMigrations) {
		t.Fatalf("the history holds %d applied runs, want %d", got, len(sqliteMigrations))
	}

	if err := migr(t, config, "down"); err != nil {
		t.Fatalf("down: %v", err)
	}

	if got := sqliteDigestOf(t, database, sqliteHistoryTable); got != before {
		t.Errorf("the plugin rollback did not restore the starting schema:\n%s",
			schema.Difference(before, got))
	}

	if got := sqliteApplied(sqliteRecorded(t, database), "down"); got != len(sqliteMigrations) {
		t.Errorf("the history holds %d rollbacks, want %d", got, len(sqliteMigrations))
	}

	t.Log("Every statement reached the database over a subprocess speaking the driver protocol, so a")
	t.Log("round trip that is clean in-process but broken across the wire fails here.")
}

// TestValidateConnectSucceedsThroughThePlugin proves `migr validate --connect` exits 0 through a plugin (review bug 1).
func TestValidateConnectSucceedsThroughThePlugin(t *testing.T) {
	bin := buildSQLitePluginBinary(t)
	config, _ := pluginProject(t, bin)

	if err := migr(t, config, "validate", "--connect"); err != nil {
		t.Fatalf("validate --connect through the plugin: %v", err)
	}

	t.Log("Every operation's verdict and rewrite was resolved after the session that read capabilities")
	t.Log("closed, which proves the plugin outlives its last connection.")
}

// pluginProject writes a migr.yaml whose database is served by the SQLite plugin binary.
func pluginProject(t *testing.T, bin string) (config, database string) {
	t.Helper()

	dir := t.TempDir()
	config = filepath.Join(dir, "migr.yaml")
	database = filepath.Join(dir, "app.db")

	body := fmt.Sprintf(`version: 1
migrations:
  dir: ./migrations
  language: sql
databases:
  default:
    driver: plugin
    plugin: %s
    dsn: %s
history:
  table: %s
lock:
  timeout: 5s
validation:
  allow_destructive: [raw]
`, bin, database, sqliteHistoryTable)

	if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
		t.Fatalf("staging migr.yaml: %v", err)
	}

	if err := os.MkdirAll(filepath.Join(dir, "migrations"), 0o750); err != nil {
		t.Fatalf("staging the migrations directory: %v", err)
	}

	for _, m := range sqliteMigrations {
		path := filepath.Join(dir, "migrations", m.name)
		if err := os.WriteFile(path, []byte(m.body), 0o600); err != nil {
			t.Fatalf("staging %s: %v", m.name, err)
		}
	}

	return config, database
}

// buildSQLitePluginBinary compiles plugins/sqlite/cmd/migr-driver-sqlite and returns its path as a migr.yaml writes it, without .exe.
func buildSQLitePluginBinary(t *testing.T) string {
	t.Helper()

	bin := filepath.Join(t.TempDir(), "migr-driver-sqlite")

	module, err := filepath.Abs(filepath.Join("..", "..", "plugins", "sqlite"))
	if err != nil {
		t.Fatalf("resolving the plugin module: %v", err)
	}

	suffix := ""
	if stdruntime.GOOS == "windows" {
		suffix = ".exe"
	}

	cmd := exec.CommandContext(t.Context(), "go", "build", "-o", bin+suffix, "./cmd/migr-driver-sqlite")
	cmd.Dir = module

	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the SQLite plugin:\n%s\n%v", out, err)
	}

	return bin
}
