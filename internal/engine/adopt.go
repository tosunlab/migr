package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/tosunlab/migr/internal/checksum"
	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/fold"
	"github.com/tosunlab/migr/internal/history"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/migration"
	"github.com/tosunlab/migr/internal/schema"
)

// Adopting a database records, without running it, the one migration that describes the schema the
// database already holds -- which is what bringing a database migr never built under migr is. The row
// is resolved rather than applied, because nothing ran: it says an operator, or migr baseline for
// them, asserted the change was there, as migr resolve --applied does for a dirty run. It carries the
// migration's real checksum, so a later edit of the file is drift like any other.
//
// The assertion is checked, not trusted. Under the lock, the migration is asked what it does, its
// operations are folded onto an empty schema, and the caller's Gap must find nothing between that and
// the live schema -- so a file that would build something else on a fresh database is refused before
// a row says it was applied. Gap is the caller's because "the same schema" is the differ's judgment
// (a type SQLite only guesses is still the type it guessed), and the differ's tests run the engine.

// ErrNotAdoptable marks a migration an adoption cannot record: the project or the database already carries others.
var ErrNotAdoptable = errors.New("this migration cannot be adopted")

// ErrNotHeld marks a database whose schema is not the one the migration to adopt describes.
var ErrNotHeld = errors.New("this database does not hold the schema the migration describes")

// Adoption asks for the first migration of a project to be recorded as applied, the database already holding it.
type Adoption struct {
	// Version is the migration to record.
	Version string
	// Reason is what the history row says about why it was recorded without running.
	Reason string
	// Gap names each difference between the live schema and the one the migration describes, none where the database holds it.
	Gap func(live, described schema.Snapshot) []string
}

// Adopted is what an adoption recorded.
type Adopted struct {
	// Migration is the migration recorded.
	Migration migration.Migration
	// Batch is the batch its row was written under.
	Batch int64
	// Checksum is what its row records, both halves.
	Checksum checksum.Checksum
	// Operations is how many operations it describes, which the database was shown to hold.
	Operations int
}

// Adopt records a project's first migration as applied without running it, once the live schema is shown to be what it describes.
func Adopt(ctx context.Context, conn driver.Conn, opts Options, ask Adoption) (Adopted, error) {
	e, err := newExecutor(conn, opts, ModeApply)
	if err != nil {
		return Adopted{}, err
	}

	return locked(ctx, e, func(ctx context.Context) (Adopted, error) { return e.adopt(ctx, ask) })
}

// adopt checks the database holds the migration and appends the row that says it was applied.
func (e *executor) adopt(ctx context.Context, ask Adoption) (Adopted, error) {
	report, err := e.reconcile(ctx)
	if err != nil {
		return Adopted{}, err
	}

	statuses, _ := report.Resolved()

	st, err := adoptable(statuses, ask.Version)
	if err != nil {
		return Adopted{}, err
	}

	emitted, err := e.ask(ctx, st.Migration, ir.Up)
	if err != nil {
		return Adopted{}, fmt.Errorf("asking what %s does: %w", st.Migration.Filename(), err)
	}

	if err := e.checkHeld(ctx, st.Migration, emitted.Operations, ask.Gap); err != nil {
		return Adopted{}, err
	}

	sum, err := checksum.OfOperations(emitted.Operations)
	if err != nil {
		return Adopted{}, fmt.Errorf("hashing what %s emits: %w", st.Migration.Filename(), err)
	}

	batch, err := allocateBatch(ctx, e.store)
	if err != nil {
		return Adopted{}, err
	}

	rec := history.Record{Batch: batch, Ordinal: firstOrdinal, Version: st.Version, Name: st.Migration.Name,
		Direction: ir.Up, Checksum: checksum.Checksum{Source: st.Source, IR: sum}, AppliedAt: e.opts.Clock(),
		Driver: e.conn.Capabilities().Driver(), Runtime: e.opts.Runtime(st.Migration)}

	if err := e.store.MarkResolved(ctx, rec, ask.Reason); err != nil {
		return Adopted{}, fmt.Errorf("recording %s as applied: %w", st.Migration.Filename(), err)
	}

	return Adopted{Migration: st.Migration, Batch: batch, Checksum: rec.Checksum,
		Operations: len(emitted.Operations)}, nil
}

// adoptable finds the migration to adopt, refusing where it is not the first or anything else is carried.
func adoptable(statuses []history.Status, version string) (history.Status, error) {
	at := slices.IndexFunc(statuses, func(st history.Status) bool { return st.Version == version })
	if at < 0 {
		return history.Status{}, fmt.Errorf("%w: no migration carries the version %s", ErrNotAdoptable, version)
	}

	for _, st := range statuses {
		if st.Version != version && st.State != history.StatePending {
			return history.Status{}, fmt.Errorf("%w: the database already carries %s, which is %s -- adoption "+
				"records the first migration of a database migr has never run", ErrNotAdoptable, st.Version, st.State)
		}
	}

	st := statuses[at]

	if at != 0 {
		return history.Status{}, fmt.Errorf("%w: %s is not the project's first migration, and adopting it "+
			"would record it as applied ahead of the ones before it", ErrNotAdoptable, st.Migration.Filename())
	}

	if st.State != history.StatePending {
		return history.Status{}, fmt.Errorf("%w: %s is already %s", ErrNotAdoptable, st.Migration.Filename(), st.State)
	}

	return st, nil
}

// checkHeld folds a migration onto an empty schema and refuses a live schema the gap finds anything between.
func (e *executor) checkHeld(ctx context.Context, m migration.Migration, ops ir.Operations,
	gap func(live, described schema.Snapshot) []string) error {
	described, refused := fold.Forward(schema.Snapshot{}, ops)
	if len(refused) > 0 {
		return fmt.Errorf("%w: %s holds an operation whose effect cannot be read off it (%s), so nothing can "+
			"show the database holds it", ErrNotHeld, m.Filename(), refused[0].Describe())
	}

	live, err := e.conn.Introspect(ctx)
	if err != nil {
		return fmt.Errorf("reading the live schema: %w", err)
	}

	if gaps := gap(*live, described); len(gaps) > 0 {
		return fmt.Errorf("%w: closing the gap between the live schema and what %s describes would take: %s",
			ErrNotHeld, m.Filename(), strings.Join(gaps, "; "))
	}

	return nil
}
