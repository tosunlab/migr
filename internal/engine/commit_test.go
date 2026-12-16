package engine

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/history"
)

// A commit can fail after every statement in its transaction succeeded: the server gives up waiting
// for a lock at COMMIT, or refuses it. Whatever the run held in memory about that transaction -- a
// cursor, a count, a recorded release, a marked ordinal -- describes work the server threw away. These
// tests fail a commit after its work succeeded and hold the run to what the server kept.

// afters renders the cursor each chunk was asked to start after, the first chunk's as "start".
func afters(slices []driver.Slice) []string {
	found := make([]string, 0, len(slices))

	for _, s := range slices {
		if len(s.After) == 0 {
			found = append(found, "start")

			continue
		}

		found = append(found, strings.Join(s.After, ","))
	}

	return found
}

// appliedVersions returns the versions a history holds an applied row for, in order.
func appliedVersions(runs []history.Record) []string {
	var found []string

	for _, r := range runs {
		if r.Outcome == history.Applied {
			found = append(found, r.Version)
		}
	}

	return found
}

func TestAMigrationWhoseCommitWaitedRunsAgainWholeAndIsRecordedOnce(t *testing.T) {
	conn := newRecorder(t, true)
	conn.store.table = true
	conn.commitFails = failingCommit(errCommitWaited, "record "+versionAt(0), 1)

	opts, notices := retrying(t, &waits{}, "abc", "de")

	result, err := Apply(t.Context(), conn, opts)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}

	if got := execs(conn, "a0"); got != 2 {
		t.Errorf("a0 was sent %d times, want 2: the commit that waited rolled the first attempt back", got)
	}

	if got := execs(conn, "d0"); got != 1 {
		t.Errorf("d0 was sent %d times, want 1: the retry belongs to the migration whose commit waited", got)
	}

	want := []string{versionAt(0) + " applied 1", versionAt(1) + " applied 2"}
	if got := outcomes(conn.store.runs); !slices.Equal(got, want) {
		t.Errorf("the history holds %q, want %q", got, want)
	}

	if result.Runs[0].Retries != 1 || len(*notices) != 1 {
		t.Errorf("the run reported %d retries and %d notices, want one of each", result.Runs[0].Retries,
			len(*notices))
	}
}

func TestACommitTheServerRefusedStopsTheRunWithNothingAppliedAndTheNextRunAppliesIt(t *testing.T) {
	w := &waits{}
	conn := newRecorder(t, true)
	conn.store.table = true
	conn.commitFails = failingCommit(errCommitRefused, "record "+versionAt(0), 1)

	opts, _ := retrying(t, w, "abc", "de")

	_, err := Apply(t.Context(), conn, opts)
	if !errors.Is(err, errCommitRefused) {
		t.Fatalf("Apply returned %v, want the refused commit", err)
	}

	if !strings.Contains(err.Error(), versionAt(0)) {
		t.Errorf("the failure does not name the migration whose commit was refused: %v", err)
	}

	if len(w.asked) != 0 || execs(conn, "d0") != 0 {
		t.Errorf("a refused commit was retried (waited %v) or the run went on (d0 sent %d times)", w.asked,
			execs(conn, "d0"))
	}

	if got := appliedVersions(conn.store.runs); len(got) != 0 {
		t.Errorf("the history holds applied rows for %v after the only commit was refused", got)
	}

	if last := conn.calls[len(conn.calls)-1]; last != "unlock" {
		t.Errorf("the run ended with %q, want the lock released", last)
	}

	conn.commitFails, conn.calls = nil, nil

	if _, err := Apply(t.Context(), conn, opts); err != nil {
		t.Fatalf("the next Apply: %v", err)
	}

	if got := appliedVersions(conn.store.runs); !slices.Equal(got, []string{versionAt(0), versionAt(1)}) {
		t.Errorf("the next run left applied rows for %v, want both migrations", got)
	}

	if got := execs(conn, "a0"); got != 1 {
		t.Errorf("the next run sent a0 %d times, want 1", got)
	}
}

func TestOnAnEngineWhoseDDLCommitsAWaitedCommitResumesAtThePartItEnded(t *testing.T) {
	conn := newRecorder(t, false)
	conn.store.table = true
	conn.commitFails = failingCommit(errCommitWaited, "record "+versionAt(0), 1)

	opts, _ := retrying(t, &waits{}, "abcd")

	if _, err := Apply(t.Context(), conn, opts); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	if got := appliedVersions(conn.store.runs); !slices.Equal(got, []string{versionAt(0)}) {
		t.Errorf("the history holds applied rows for %v, want the one migration once", got)
	}

	for _, sql := range []string{"a0", "b1", "c2", "d3"} {
		if got := execs(conn, sql); got != 1 {
			t.Errorf("%s was sent %d times, want 1: it committed as it ran, before the commit that waited",
				sql, got)
		}
	}

	t.Log("Every statement survived the commit that waited and only the applied row did not, so the")
	t.Log("retry skips every statement and still writes the row. Skipping the last part whole, it")
	t.Log("reported the migration applied and recorded nothing, and the next run applied it again.")
}

func TestABareLastStatementWhoseHistoryWriteWaitedIsRecordedAppliedOnce(t *testing.T) {
	conn := newRecorder(t, false)
	conn.store.table = true
	conn.store.recordBusy = 1

	opts, _ := retrying(t, &waits{}, "abC")

	if _, err := Apply(t.Context(), conn, opts); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	want := []string{versionAt(0) + " dirty 1", versionAt(0) + " applied 2"}
	if got := outcomes(conn.store.runs); !slices.Equal(got, want) {
		t.Errorf("the history holds %q, want %q", got, want)
		t.Log("C2 ran outside any transaction and the applied row after it waited on a lock. The")
		t.Log("retry skipped the part C2 ran in, so the run reported success over a dirty row the next")
		t.Log("run refuses as a migration that left the schema between states.")
	}

	for _, sql := range []string{"a0", "b1", "C2"} {
		if got := execs(conn, sql); got != 1 {
			t.Errorf("%s was sent %d times, want 1", sql, got)
		}
	}
}

func TestALaterChunkWhoseCommitWaitedIsRetriedFromTheCursorThatCommitted(t *testing.T) {
	opts, _, conn, table := chunked(t, 25, 10)
	opts.Backoff = Exponential{Base: 100 * time.Millisecond, Cap: time.Second, Retries: 3}
	opts.Sleep = (&waits{}).sleep
	conn.commitFails = failingCommit(errCommitWaited, "chunk", 2)

	result, err := Apply(t.Context(), conn, opts)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}

	if got, want := afters(table.slices), []string{"start", "10", "10", "20"}; !slices.Equal(got, want) {
		t.Errorf("the chunks started after %q, want %q", got, want)
		t.Log("The second chunk's commit waited and rolled back, so the cursor the server holds is the")
		t.Log("first chunk's. A retry from the cursor the rolled-back chunk reached skips ten rows.")
	}

	if run := result.Runs[0]; run.Chunks != 3 || run.Written != 25 {
		t.Errorf("the run reported %d chunks writing %d rows, want 3 and 25: a rolled-back chunk wrote nothing",
			run.Chunks, run.Written)
	}

	want := []string{versionAt(0) + " dirty 1", versionAt(0) + " applied 2", versionAt(1) + " applied 3"}
	if got := outcomes(conn.store.runs); !slices.Equal(got, want) {
		t.Errorf("the history holds %q, want %q: what a run whose commits all succeed records", got, want)
	}
}

func TestAFirstChunkWhoseCommitWasRefusedLeavesNoCheckpointAndTheNextRunStartsOver(t *testing.T) {
	opts, _, conn, table := chunked(t, 25, 10)
	opts.Backoff = Exponential{Base: 100 * time.Millisecond, Cap: time.Second, Retries: 3}
	opts.Sleep = (&waits{}).sleep
	conn.commitFails = failingCommit(errCommitRefused, "chunk", 1)

	if _, err := Apply(t.Context(), conn, opts); !errors.Is(err, errCommitRefused) {
		t.Fatalf("Apply returned %v, want the refused commit", err)
	}

	if len(conn.store.cps) != 0 || len(appliedVersions(conn.store.runs)) != 0 {
		t.Errorf("a refused first chunk left checkpoints %+v and history %q", conn.store.cps,
			outcomes(conn.store.runs))
	}

	conn.commitFails, table.slices = nil, nil

	if _, err := Apply(t.Context(), conn, opts); err != nil {
		t.Fatalf("the next Apply: %v", err)
	}

	if got, want := afters(table.slices), []string{"start", "10", "20"}; !slices.Equal(got, want) {
		t.Errorf("the next run's chunks started after %q, want %q", got, want)
	}

	if got := appliedVersions(conn.store.runs); !slices.Equal(got, []string{versionAt(0), versionAt(1)}) {
		t.Errorf("the next run left applied rows for %v, want both migrations", got)
	}
}

func TestABatchWhoseReleaseCommitWasRefusedRecordsTheReleaseWhenItNextApplies(t *testing.T) {
	opts, conn := phased(t, "r1")
	opts.Gates = nil
	conn.commitFails = failingCommit(errCommitRefused, "release r1", 1)

	if _, err := Apply(t.Context(), conn, opts); !errors.Is(err, errCommitRefused) {
		t.Fatalf("Apply returned %v, want the refused commit", err)
	}

	if len(conn.store.releases) != 0 || len(appliedVersions(conn.store.runs)) != 0 {
		t.Errorf("a refused commit left releases %+v and history %q", conn.store.releases,
			outcomes(conn.store.runs))
	}

	conn.commitFails = nil

	if _, err := Apply(t.Context(), conn, opts); err != nil {
		t.Fatalf("the next Apply: %v", err)
	}

	first := slices.IndexFunc(conn.store.runs, func(r history.Record) bool { return r.Outcome == history.Applied })
	if first < 0 || len(conn.store.releases) != 1 || conn.store.releases[0].Name != "r1" ||
		conn.store.releases[0].Batch != conn.store.runs[first].Batch {
		t.Errorf("the next run recorded releases %+v over history %+v, want r1 for the batch that applied",
			conn.store.releases, conn.store.runs)
	}
}

func TestACopyChunkWhoseCommitWaitedIsCopiedAgainAndCountedOnce(t *testing.T) {
	w := newWorld(7)
	w.at = func(string) { w.confirm() }
	w.commitFails = failingCommit(errCommitWaited, "copy", 2)

	c := connect(t, w)
	opts := shadowRun(t, c)
	opts.Backoff = Exponential{Base: 100 * time.Millisecond, Cap: time.Second, Retries: 3}

	result, err := Apply(t.Context(), c, opts)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}

	checkCutOver(t, w)

	if copied := result.Runs[0].Shadow.Copied; copied != 7 {
		t.Errorf("the copy of 7 rows reports %d copied after a copy chunk's commit waited", copied)
	}

	if copied := w.states[shadowVersion].Copied; copied != 7 {
		t.Errorf("the recorded state counts %d rows copied, want 7", copied)
	}
}

func TestACutoverWhoseCommitWaitedSwapsOnceAndIsRecordedOnce(t *testing.T) {
	w := newWorld(7)
	newApp(w, 3, "")
	w.commitFails = failingCommit(errCommitWaited, "swap", 1)

	c := connect(t, w)
	opts := shadowRun(t, c)
	opts.Backoff = Exponential{Base: 100 * time.Millisecond, Cap: time.Second, Retries: 3}

	if _, err := Apply(t.Context(), c, opts); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	checkCutOver(t, w)

	if got := rowOutcomes(w); !slices.Equal(got, []string{"dirty", "applied"}) {
		t.Errorf("the history reads %v, want the dirty row the start writes and one applied row", got)
	}
}

func TestACutoverWhoseCommitWasRefusedLeavesTheTableInPlaceForTheNextRunToCutOver(t *testing.T) {
	w := newWorld(7)
	newApp(w, 3, "")
	w.commitFails = failingCommit(errCommitRefused, "swap", 1)

	c := connect(t, w)

	if _, err := Apply(t.Context(), c, shadowRun(t, c)); !errors.Is(err, errCommitRefused) {
		t.Fatalf("Apply returned %v, want the refused commit", err)
	}

	if _, retired := w.tables[shadowRetired]; retired {
		t.Error("the original was retired by a cutover whose commit the server refused")
	}

	if stage := w.states[shadowVersion].Stage; stage == history.StageCutOver {
		t.Errorf("the state reads %q after the cutover's commit was refused", stage)
	}

	w.commitFails = nil

	if _, err := Apply(t.Context(), c, shadowRun(t, c)); err != nil {
		t.Fatalf("the next Apply: %v", err)
	}

	checkCutOver(t, w)
}
