package cli

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/engine"
	"github.com/tosunlab/migr/internal/history"
	"github.com/tosunlab/migr/internal/migration"
)

// Under actTables each migration creates a table of its own, and a squash creates one per version it
// declares it folded in -- which is what the squash migr writes does, read off the source the way a
// real runtime reads it. So the database these tests stage is three applied tables, and the squash
// folds all three.

// threeApplied stages a Go project of three migrations, every one applied.
func threeApplied(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := goProject(t, "first", "second", "third")
	if _, _, err := runScripted(t, dir, actTables, drivers, "up"); err != nil {
		t.Fatalf("staging three applied migrations: %v", err)
	}

	return dir, f, drivers
}

// squashedAll stages those three migrations folded into one squash.
func squashedAll(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := threeApplied(t)
	if _, _, err := runScripted(t, dir, actTables, drivers, "squash", "--to", versionAt(2)); err != nil {
		t.Fatalf("squashing all three: %v", err)
	}

	return dir, f, drivers
}

// oneApplied stages a Go project of one applied migration, which no squash can fold into fewer.
func oneApplied(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := goProject(t, "first")
	if _, _, err := runScripted(t, dir, actTables, drivers, "up"); err != nil {
		t.Fatalf("staging one applied migration: %v", err)
	}

	return dir, f, drivers
}

// partlySquashed stages a database that ran only the first of the three migrations a squash folds in.
func partlySquashed(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := squashedAll(t)
	f.runs = f.runs[:1]

	return dir, f, drivers
}

// squashFile names the file a squash of all three migrations is written to.
func squashFile(t *testing.T) string {
	t.Helper()

	m, err := migration.Following(versionAt(2), defaultSquashName, ".go")
	if err != nil {
		t.Fatalf("naming the squash: %v", err)
	}

	return m.Filename()
}

// filesIn lists the migrations directory, sorted.
func filesIn(t *testing.T, dir string) []string {
	t.Helper()

	entries, err := os.ReadDir(filepath.Join(dir, scaffoldDir))
	if err != nil {
		t.Fatalf("reading the migrations directory: %v", err)
	}

	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}

	return names
}

func TestASquashReplacesTheMigrationsItFoldsInWithOneThatDeclaresThem(t *testing.T) {
	dir, _, _ := squashedAll(t)

	want := []string{squashFile(t)}
	if got := filesIn(t, dir); !slices.Equal(got, want) {
		t.Fatalf("the migrations directory holds %v, want %v", got, want)
	}

	body, err := os.ReadFile(filepath.Join(dir, scaffoldDir, squashFile(t)))
	if err != nil {
		t.Fatalf("reading the squash: %v", err)
	}

	if !strings.Contains(string(body), `Replaces() []string`) || !strings.Contains(string(body), versionAt(0)) ||
		!strings.Contains(string(body), versionAt(2)) {
		t.Errorf("the squash does not declare all three versions it folded in:\n%s", body)
	}
}

func TestADatabaseThatRanEverythingASquashFoldsInTakesItAsAppliedAndRecordsIt(t *testing.T) {
	dir, f, drivers := squashedAll(t)

	stdout, _, err := runScripted(t, dir, actTables, drivers, "status")
	if err != nil || !strings.Contains(stdout, "a squash: the database ran the 3 migrations it folded in") ||
		strings.Contains(stdout, "missing") {
		t.Fatalf("status after the squash returned %v:\n%s\nwant the squash applied and nothing missing", err,
			stdout)
	}

	before := len(f.statements)

	if _, _, err := runScripted(t, dir, actTables, drivers, "up"); err != nil || len(f.statements) != before {
		t.Fatalf("up after the squash returned %v and executed %v", err, f.statements[before:])
	}

	last := f.runs[len(f.runs)-1]
	if last.Version != strings.SplitN(squashFile(t), "_", 2)[0] || last.Outcome != history.Resolved {
		t.Errorf("up recorded %+v last, want the squash resolved", last)
		t.Log("Its own row is what a later squash folding this one in finds carried.")
	}
}

func TestAFreshDatabaseRunsTheSquashAndEverythingAfterIt(t *testing.T) {
	dir, f, drivers := squashedAll(t)
	write(t, filepath.Join(dir, scaffoldDir, versionAt(9)+"_fourth.go"), "package migrations\n")
	f.runs, f.statements = nil, nil

	if _, _, err := runScripted(t, dir, actTables, drivers, "up"); err != nil {
		t.Fatalf("up on a fresh database: %v", err)
	}

	if len(f.statements) != 4 || len(f.runs) != 2 {
		t.Errorf("a fresh database ran %v and recorded %+v, want the squash's three tables and the fourth's "+
			"one, in two runs", f.statements, f.runs)
	}
}

func TestADatabasePartwayThroughWhatASquashFoldsInIsRefused(t *testing.T) {
	dir, f, drivers := partlySquashed(t)
	before := len(f.statements)

	_, _, err := runScripted(t, dir, actTables, drivers, "up")
	if !errors.Is(err, engine.ErrPartial) || len(f.statements) != before {
		t.Fatalf("up over a database half through the squash returned %v and executed %v, want ErrPartial",
			err, f.statements[before:])
	}

	stdout, _, err := runScripted(t, dir, actTables, drivers, "status")
	if err != nil || !strings.Contains(stdout, "partial") {
		t.Errorf("status over it returned %v:\n%s\nwant the squash shown partial", err, stdout)
	}
}

func TestASquashFoldsOnlyAPrefixOfTheRunOrder(t *testing.T) {
	first, second, third := migrationAt(0, "first"), migrationAt(1, "second"), migrationAt(2, "third")

	if _, err := runFirst([]migration.Migration{first, third, second}, versionAt(1)); !errors.Is(err, errNotAPrefix) {
		t.Errorf("a squash through %s, which a dependency moved after a newer one, returned %v", versionAt(1), err)
		t.Log("Folding it in would carry the newer one's schema too, ahead of migrations it never ran before.")
	}

	if _, err := runFirst([]migration.Migration{second, first, third}, versionAt(0)); !errors.Is(err, errNotAPrefix) {
		t.Errorf("a squash through %s, which runs after a newer one, returned %v", versionAt(0), err)
	}

	folded, err := runFirst([]migration.Migration{first, second, third}, versionAt(1))
	if err != nil || len(folded) != 2 {
		t.Errorf("a squash of the first two returned %v, %v", folded, err)
	}
}

func TestASquashThatSplitsAPhasedChangeIsRefused(t *testing.T) {
	first, second := migrationAt(0, "first"), migrationAt(1, "second")
	phases := migration.Phases{
		first.Version:  {Change: "users.email", Name: "expand"},
		second.Version: {Change: "users.email", Name: "contract", After: "expand"},
	}

	if err := wholeChanges([]migration.Migration{first}, []migration.Migration{second}, phases); !errors.Is(err,
		errSplitsAChange) {
		t.Errorf("folding in expand and leaving contract returned %v, want errSplitsAChange", err)
		t.Log("contract waits on expand by name, and no file would declare it any more.")
	}

	if err := wholeChanges([]migration.Migration{first, second}, nil, phases); err != nil {
		t.Errorf("folding in the whole change returned %v", err)
	}
}

func TestASquashThatDoesNotRebuildWhatItFoldedInPutsEveryFileBack(t *testing.T) {
	dir, _, drivers := threeApplied(t)
	before := filesIn(t, dir)

	_, _, err := runScripted(t, dir, actTablesShort, drivers, "squash", "--to", versionAt(2))
	if !errors.Is(err, errSquashNotRebuilt) {
		t.Fatalf("a squash that rebuilds one table of two returned %v, want errSquashNotRebuilt", err)
	}

	if got := filesIn(t, dir); !slices.Equal(got, before) {
		t.Errorf("the failed squash left %v, want %v back", got, before)
	}
}
