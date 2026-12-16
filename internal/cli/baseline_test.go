package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/engine"
	"github.com/tosunlab/migr/internal/history"
	"github.com/tosunlab/migr/internal/schema"
)

// A baseline writes through the scripted runtime's project, so the file it writes is answered for with
// actTypes' create_table -- which projectedSchema is exactly what builds. A live schema other than that
// is a migration that does not rebuild the database, which is the adoption's own check to catch.

// baselineProject stages a Go project with no migrations over a database holding what actTypes builds.
func baselineProject(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := goProject(t)
	f.live = projectedSchema(t)

	return dir, f, drivers
}

// emptySQLProject stages a project in the sql format with no migrations yet, which nothing writes a baseline in.
func emptySQLProject(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	return project(t)
}

// recordedWithoutMigrations stages a database migr has run against, under a project that has lost its migrations.
func recordedWithoutMigrations(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := appliedGoProjectAfterNoon(t)
	if err := os.Remove(filepath.Join(dir, scaffoldDir, versionAt(1)+"_second.go")); err != nil {
		t.Fatalf("removing the applied migration: %v", err)
	}

	return dir, f, drivers
}

// emptyDatabase stages a project over a database holding no table or view at all.
func emptyDatabase(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := baselineProject(t)
	f.live = &schema.Snapshot{}

	return dir, f, drivers
}

// inexpressibleDatabase stages a project over a database holding a table no operation expresses.
func inexpressibleDatabase(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := baselineProject(t)
	f.live = unexpressableSchema(t)

	return dir, f, drivers
}

// misdescribedDatabase stages a database the migration a baseline writes for it does not rebuild.
func misdescribedDatabase(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := baselineProject(t)
	f.live = driftedSchema(t)

	return dir, f, drivers
}

// lockedBaseline stages a baseline whose adoption cannot take the migration lock.
func lockedBaseline(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := baselineProject(t)
	f.lockErr = driver.ErrLockTimeout

	return dir, f, drivers
}

func TestABaselineRecordsTheMigrationThatCreatesTheLiveSchemaSoNothingIsLeftToRunOrDiffer(t *testing.T) {
	dir, f, drivers := baselineProject(t)

	stdout, _, err := runDiffing(t, dir, actTypes, drivers, "baseline")
	if err != nil {
		t.Fatalf("baseline: %v", err)
	}

	written := generatedFiles(t, dir)
	if len(written) != 1 || !strings.HasSuffix(written[0], "_baseline.go") {
		t.Fatalf("baseline wrote %v, want one migration named baseline", written)
	}

	if len(f.runs) != 1 || f.runs[0].Outcome != history.Resolved || f.runs[0].Error != baselineReason {
		t.Fatalf("the history holds %+v, want one resolved row giving the baseline's reason", f.runs)
	}

	if len(f.statements) != 0 {
		t.Errorf("a baseline executed %v, over a database that already holds what it describes", f.statements)
	}

	if !strings.Contains(stdout, "create_table") || !strings.Contains(stdout, "nothing ran") {
		t.Errorf("the report does not say what was written and that nothing ran:\n%s", stdout)
	}

	if _, _, err := runDiffing(t, dir, actTypes, drivers, "up"); err != nil || len(f.statements) != 0 {
		t.Errorf("migr up after a baseline returned %v and executed %v, want nothing to run", err, f.statements)
	}

	if _, _, err := runDiffing(t, dir, actTypes, drivers, "diff", "--check"); err != nil {
		t.Errorf("a drift check right after a baseline returned %v, want no gap", err)
	}

	if _, _, err := runDiffing(t, dir, actTypes, drivers, "baseline"); !errors.Is(err, errProjectStarted) {
		t.Errorf("a second baseline in the same second returned %v, want the project's migrations named", err)
		t.Log("The version it would claim is the first one's, and a collision is not why it is refused.")
	}
}

func TestABaselineThatCannotBeRecordedLeavesNoMigrationBehind(t *testing.T) {
	for name, stage := range map[string]func(*testing.T) (string, *fake, *driver.Registry){
		"the lock is held":                  lockedBaseline,
		"the migration does not rebuild it": misdescribedDatabase,
	} {
		t.Run(name, func(t *testing.T) {
			dir, f, drivers := stage(t)

			if _, _, err := runDiffing(t, dir, actTypes, drivers, "baseline"); err == nil {
				t.Fatal("baseline succeeded")
			}

			if written := generatedFiles(t, dir); len(written) != 0 || len(f.runs) != 0 {
				t.Errorf("a baseline that recorded nothing left %v behind, with history %+v", written, f.runs)
				t.Log("A migration left unrecorded is pending, and the next migr up runs it against the")
				t.Log("very tables it creates.")
			}
		})
	}
}

func TestABaselineOverADatabaseItDoesNotRebuildBlamesMigrNotTheDatabase(t *testing.T) {
	dir, _, drivers := misdescribedDatabase(t)

	_, _, err := runDiffing(t, dir, actTypes, drivers, "baseline")
	if !errors.Is(err, engine.ErrNotHeld) || !strings.Contains(err.Error(), scriptedTable) {
		t.Fatalf("baseline returned %v, want ErrNotHeld naming %s", err, scriptedTable)
	}
}

func TestABaselineRefusesADatabaseHoldingWhatNoOperationExpressesAndNamesIt(t *testing.T) {
	dir, _, drivers := inexpressibleDatabase(t)

	_, _, err := runDiffing(t, dir, actTypes, drivers, "baseline")
	if !errors.Is(err, errInexpressible) || !strings.Contains(err.Error(), "legacy") {
		t.Fatalf("baseline returned %v, want a refusal naming legacy", err)
	}

	if written := generatedFiles(t, dir); len(written) != 0 {
		t.Errorf("a refused baseline wrote %v", written)
	}
}
