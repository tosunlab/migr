package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/cli"
	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/driver/sqlite"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// legacyOperations build the schema of a database some other tool made, which a baseline adopts.
func legacyOperations() ir.Operations {
	return ir.Operations{
		ir.CreateTable{Table: "people", Columns: []ir.Column{
			{Name: "id", Type: mustLogical("int64")},
			{Name: "email", Type: mustLogical("string(255)")},
			{Name: "note", Type: mustLogical("text"), Nullable: true, Default: ir.Literal("")},
		}, PrimaryKey: []string{"id"}},
		ir.AddIndex{Table: "people", Name: "idx_people_email", Columns: []string{"email"}},
		ir.AddUnique{Table: "people", Name: "uq_people_email", Columns: []string{"email"}},
		ir.CreateTable{Table: "memberships", Columns: []ir.Column{
			{Name: "id", Type: mustLogical("int64")},
			{Name: "person_id", Type: mustLogical("int64")},
		}, PrimaryKey: []string{"id"}},
		ir.AddForeignKey{Table: "memberships", Name: "fk_memberships_person", Columns: []string{"person_id"},
			ReferencesTable: "people", ReferencesColumns: []string{"id"}, OnDelete: schema.ActionCascade},
	}
}

// baselineProject writes a Go project with no migrations over a database another tool built, and a second config over a fresh one.
func baselineProject(t *testing.T) (config, database, fresh, freshDatabase string) {
	t.Helper()

	config, database = diffProject(t)

	dir := filepath.Dir(config)
	if err := os.Remove(filepath.Join(dir, "migrations", "20260930T120000_add_people.go")); err != nil {
		t.Fatalf("emptying the project: %v", err)
	}

	freshDatabase = filepath.Join(dir, "fresh.db")
	fresh = filepath.Join(dir, "fresh.yaml")

	body, err := os.ReadFile(config)
	if err != nil {
		t.Fatalf("reading migr.yaml: %v", err)
	}

	write(t, fresh, strings.Replace(string(body), "dsn: "+database, "dsn: "+freshDatabase, 1))

	d, err := sqlite.New(driver.Options{HistoryTable: diffHistoryTable})
	if err != nil {
		t.Fatalf("building the driver: %v", err)
	}

	conn := sqliteOpened(t, database, diffHistoryTable)
	for _, op := range legacyOperations() {
		apply(context.WithoutCancel(t.Context()), t, d, conn, op)
	}

	return config, database, fresh, freshDatabase
}

func TestABaselineAdoptsADatabaseAndRebuildsItExactlyOnAFreshOne(t *testing.T) {
	config, database, fresh, freshDatabase := baselineProject(t)

	out := migrOut(t, config, "baseline")
	if !strings.Contains(out, "recorded it as applied") || !strings.Contains(out, "add_foreign_key") {
		t.Fatalf("baseline did not report writing and recording the schema:\n%s", out)
	}

	generated := diffGenerated(t, config)
	if len(generated) != 1 || !strings.HasSuffix(generated[0], "_baseline.go") {
		t.Fatalf("baseline wrote %v, want one migration named baseline", generated)
	}

	if out := migrOut(t, config, "status"); !strings.Contains(out, "applied") {
		t.Errorf("status after a baseline does not show it applied:\n%s", out)
	}

	if out, err := migrReport(t, config, "diff", "--check"); err != nil {
		t.Errorf("a drift check right after a baseline ended %v:\n%s", err, out)
	}

	if err := migr(t, fresh, "up"); err != nil {
		t.Fatalf("up on a fresh database: %v", err)
	}

	adopted := introspected(t, database)
	rebuilt := introspected(t, freshDatabase)

	if !rebuilt.Equal(adopted) {
		t.Errorf("the baseline rebuilt\n%+v\non a fresh database, want what it adopted\n%+v", rebuilt, adopted)
		t.Log("A baseline is the first migration of every database built from here on, so it has")
		t.Log("to build the one it was read from.")
	}

	_, err := migrReport(t, config, "baseline")
	if code := cli.ExitCode(err); code != cli.ExitValidation {
		t.Errorf("a second baseline exited %d, want %d: %v", code, cli.ExitValidation, err)
	}
}

// introspected reads a SQLite database's schema back, canonical so two of them compare.
func introspected(t *testing.T, database string) schema.Snapshot {
	t.Helper()

	conn := sqliteOpened(t, database, diffHistoryTable)

	live, err := conn.Introspect(context.WithoutCancel(t.Context()))
	if err != nil {
		t.Fatalf("introspecting %s: %v", database, err)
	}

	return live.Canonical()
}
