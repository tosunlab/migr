package engine

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/history"
	"github.com/tosunlab/migr/internal/ir"
)

// squashed stages a project holding one squash, the third staged migration, which folded in the first two.
func squashed(t *testing.T, ran ...history.Record) (*recorder, Options) {
	t.Helper()

	opts, _ := staged(t, "a", "b", "c")
	opts.Migrations = []history.File{opts.Migrations[2].Replacing([]string{versionAt(0), versionAt(1)})}

	conn := newRecorder(t, true)
	conn.store.table = true
	conn.store.runs = ran

	return conn, opts
}

func TestApplyRecordsASquashWhoseEveryMemberRanOnceAndRunsNothing(t *testing.T) {
	conn, opts := squashed(t, ran(t, 0, 1, 1), ran(t, 1, 1, 2))

	result, err := Apply(t.Context(), conn, opts)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}

	want := []Anchored{{Version: versionAt(2), Through: []string{versionAt(0), versionAt(1)}}}
	if len(result.Anchored) != 1 || result.Anchored[0].Version != want[0].Version ||
		!slices.Equal(result.Anchored[0].Through, want[0].Through) {
		t.Fatalf("Apply anchored %+v, want %+v", result.Anchored, want)
	}

	last := conn.store.runs[len(conn.store.runs)-1]
	if last.Version != versionAt(2) || last.Outcome != history.Resolved || last.Direction != ir.Up ||
		last.Checksum.Source != sumOf(2).Source {
		t.Errorf("the squash's row is %+v, want a resolved up row with its file's digest", last)
	}

	if sent := executed(conn); len(sent) != 0 {
		t.Errorf("anchoring a squash executed %v", sent)
	}

	rows := len(conn.store.runs)

	again, err := Apply(t.Context(), conn, opts)
	if err != nil || len(again.Anchored) != 0 || len(conn.store.runs) != rows {
		t.Errorf("a second Apply returned %v, anchored %+v and left %d rows, want nothing new from %d",
			err, again.Anchored, len(conn.store.runs), rows)
		t.Log("Once the squash has its own row, its own runs answer for it.")
	}
}

func TestApplyRefusesASquashTheDatabaseRanOnlyPartOf(t *testing.T) {
	conn, opts := squashed(t, ran(t, 0, 1, 1))

	_, err := Apply(t.Context(), conn, opts)
	if !errors.Is(err, ErrPartial) || !strings.Contains(err.Error(), versionAt(0)) {
		t.Fatalf("Apply over a database half through the squash returned %v, want ErrPartial naming %s", err,
			versionAt(0))
	}

	if len(conn.store.runs) != 1 || len(executed(conn)) != 0 {
		t.Errorf("a refused run wrote %+v and executed %v", conn.store.runs, executed(conn))
		t.Log("Running the squash would create the tables the first member already created.")
	}
}

func TestAnAnchoredSquashRollsBackLikeAnyAppliedMigration(t *testing.T) {
	conn, opts := squashed(t, ran(t, 0, 1, 1), ran(t, 1, 1, 2))

	if _, err := Apply(t.Context(), conn, opts); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	result, err := Rollback(t.Context(), conn, opts)
	if err != nil || len(result.Runs) != 1 || result.Runs[0].Migration.Version != versionAt(2) {
		t.Fatalf("Rollback returned %+v, %v, want the squash undone", result, err)
	}
}
