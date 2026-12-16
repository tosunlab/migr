package engine

import (
	"context"
	"fmt"
	"strings"

	"github.com/tosunlab/migr/internal/checksum"
	"github.com/tosunlab/migr/internal/history"
	"github.com/tosunlab/migr/internal/ir"
)

// A squash a database carries only through the runs of what it folded in has no row of its own, and
// migr up gives it one: resolved, since nothing ran, with the squash's real checksum. That makes the
// squash drift-checked on that database like any applied migration, and it is what a later squash,
// folding this one in, finds carried -- a database that ran migr up in this squash's era has its row
// however it got here, so the later squash's rule is still "every member carried".

// Anchored is a squash migr up recorded as applied because the database ran everything it folded in.
type Anchored struct {
	// Version is the squash's version.
	Version string
	// Through are the versions whose runs account for it.
	Through []string
}

// anchorSquashes records every squash the database carries only through what it folded in, in a batch of its own.
func (e *executor) anchorSquashes(ctx context.Context, report history.Report) ([]Anchored, error) {
	statuses, _ := report.Resolved()

	var (
		anchored []Anchored
		batch    int64
		ordinal  int32 = firstOrdinal
	)

	for _, st := range statuses {
		if st.State != history.StateApplied || len(st.Through) == 0 {
			continue
		}

		if batch == 0 {
			var err error
			if batch, err = allocateBatch(ctx, e.store); err != nil {
				return anchored, err
			}
		}

		if err := e.anchor(ctx, st, batch, ordinal); err != nil {
			return anchored, err
		}

		anchored = append(anchored, Anchored{Version: st.Version, Through: st.Through})
		ordinal++
	}

	return anchored, nil
}

// anchor asks a squash what it emits and appends the resolved row that says the database holds it.
func (e *executor) anchor(ctx context.Context, st history.Status, batch int64, ordinal int32) error {
	emitted, err := e.ask(ctx, st.Migration, ir.Up)
	if err != nil {
		return fmt.Errorf("asking what %s does: %w", st.Migration.Filename(), err)
	}

	rec, err := e.assertedRow(st, emitted.Operations, batch, ordinal)
	if err != nil {
		return err
	}

	reason := fmt.Sprintf("squash: the database ran every migration it folded in (%s)",
		strings.Join(st.Through, ", "))
	if err := e.store.MarkResolved(ctx, rec, reason); err != nil {
		return fmt.Errorf("recording %s as applied: %w", st.Migration.Filename(), err)
	}

	return nil
}

// assertedRow builds the resolved up row for a migration nothing ran, carrying its file's and its operations' digests.
func (e *executor) assertedRow(st history.Status, ops ir.Operations, batch int64,
	ordinal int32) (history.Record, error) {
	sum, err := checksum.OfOperations(ops)
	if err != nil {
		return history.Record{}, fmt.Errorf("hashing what %s emits: %w", st.Migration.Filename(), err)
	}

	return history.Record{Batch: batch, Ordinal: ordinal, Version: st.Version, Name: st.Migration.Name,
		Direction: ir.Up, Checksum: checksum.Checksum{Source: st.Source, IR: sum}, AppliedAt: e.opts.Clock(),
		Driver: e.conn.Capabilities().Driver(), Runtime: e.opts.Runtime(st.Migration)}, nil
}
