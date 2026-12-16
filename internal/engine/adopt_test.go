package engine

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/history"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// adopting stages a project whose first migration creates people, over a database that holds what it describes where held is true.
func adopting(t *testing.T, held bool, specs ...string) (*recorder, Options) {
	t.Helper()

	opts, src := staged(t, specs...)
	src.ops[versionAt(0)] = ir.Operations{ir.CreateTable{Table: "people",
		Columns: []ir.Column{{Name: "id", Type: mustType(t, "int64")}}, PrimaryKey: []string{"id"}}}

	conn := newRecorder(t, true)
	conn.live = &schema.Snapshot{}

	if held {
		conn.live = &schema.Snapshot{Tables: []schema.Table{{Name: "people",
			Columns:    []schema.Column{{Name: "id", Type: liveType(t, "int64", "bigint")}},
			PrimaryKey: &schema.PrimaryKey{Columns: []string{"id"}}}}}
	}

	return conn, opts
}

// adoption asks to adopt one version, judged by strictGap.
func adoption(version string) Adoption {
	return Adoption{Version: version, Reason: "adopted", Gap: strictGap}
}

// strictGap finds a difference wherever two schemas are not identical, which is all an engine test needs of the differ.
func strictGap(live, described schema.Snapshot) []string {
	if live.Canonical().Equal(described.Canonical()) {
		return nil
	}

	return []string{"the two differ"}
}

func TestAdoptRecordsTheFirstMigrationAsResolvedWithItsChecksumAndRunsNothing(t *testing.T) {
	conn, opts := adopting(t, true, "a")

	adopted, err := Adopt(t.Context(), conn, opts, adoption(versionAt(0)))
	if err != nil {
		t.Fatalf("Adopt: %v", err)
	}

	runs := conn.store.runs
	if len(runs) != 1 || runs[0].Outcome != history.Resolved || runs[0].Version != versionAt(0) ||
		runs[0].Direction != ir.Up || runs[0].Checksum != adopted.Checksum {
		t.Fatalf("the history holds %+v, want one resolved up row for %s", runs, versionAt(0))
	}

	if adopted.Checksum.Source != sumOf(0).Source || adopted.Checksum.IR == (sumOf(0).IR) {
		t.Errorf("the row records %v, want the file's source digest and the emitted IR's own", adopted.Checksum)
	}

	if slices.ContainsFunc(conn.calls, func(c string) bool { return strings.HasPrefix(c, "exec") }) {
		t.Errorf("an adoption ran a statement: %v", conn.calls)
	}

	if !slices.Contains(conn.calls, "lock") || !slices.Contains(conn.calls, "introspect") {
		t.Errorf("an adoption did not read the live schema under the lock: %v", conn.calls)
	}

	log, err := history.Read(t.Context(), conn.store)
	if err != nil {
		t.Fatalf("reading the history back: %v", err)
	}

	if statuses, _ := history.Reconcile(opts.Migrations, log).Resolved(); statuses[0].State != history.StateApplied {
		t.Errorf("the adopted migration reconciles to %s, want applied", statuses[0].State)
	}
}

func TestAdoptRefusesADatabaseThatDoesNotHoldWhatTheMigrationDescribes(t *testing.T) {
	conn, opts := adopting(t, false, "a")

	_, err := Adopt(t.Context(), conn, opts, adoption(versionAt(0)))
	if !errors.Is(err, ErrNotHeld) || !strings.Contains(err.Error(), "the two differ") {
		t.Fatalf("Adopt over a database without people returned %v, want ErrNotHeld carrying the gap", err)
	}

	if len(conn.store.runs) != 0 {
		t.Errorf("a refused adoption recorded %+v", conn.store.runs)
		t.Log("A row saying a migration is applied where its schema is not is the lie a fresh")
		t.Log("database built from the migrations would then disagree with.")
	}
}

func TestAdoptRefusesAMigrationThatIsNotTheProjectsFirst(t *testing.T) {
	conn, opts := adopting(t, true, "a", "b")

	if _, err := Adopt(t.Context(), conn, opts, adoption(versionAt(1))); !errors.Is(err, ErrNotAdoptable) {
		t.Fatalf("adopting the second migration returned %v, want ErrNotAdoptable", err)
	}
}

func TestAdoptRefusesADatabaseThatAlreadyCarriesAMigration(t *testing.T) {
	conn, opts := adopting(t, true, "a", "b")
	conn.store.table = true
	conn.store.runs = []history.Record{ran(t, 1, 1, 1)}

	_, err := Adopt(t.Context(), conn, opts, adoption(versionAt(0)))
	if !errors.Is(err, ErrNotAdoptable) || !strings.Contains(err.Error(), versionAt(1)) {
		t.Fatalf("adopting into a database migr has run returned %v, want ErrNotAdoptable naming %s", err,
			versionAt(1))
	}
}
