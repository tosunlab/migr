package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/tosunlab/migr/internal/diff"
	"github.com/tosunlab/migr/internal/engine"
	"github.com/tosunlab/migr/internal/history"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/migration"
	"github.com/tosunlab/migr/internal/remedy"
	"github.com/tosunlab/migr/internal/schema"
)

// defaultBaselineName is what a baseline migration is called when the invocation names nothing.
const defaultBaselineName = "baseline"

// baselineReason is what the history row a baseline appends says about why nothing ran.
const baselineReason = "migr baseline: the database already held the schema this migration describes"

// errProjectStarted marks a baseline asked of a project that already has migrations.
var errProjectStarted = errors.New("a baseline starts a project, and this one already has migrations")

// errDatabaseRecorded marks a baseline asked of a database migr already keeps a history for.
var errDatabaseRecorded = errors.New("this database already has a migration history")

// errNothingToBaseline marks a database that holds no table or view to describe.
var errNothingToBaseline = errors.New("this database holds no table or view, so there is no schema to baseline")

// errInexpressible marks a database holding something no migration operation expresses.
var errInexpressible = errors.New("this database holds what no migration operation expresses")

// newBaselineCmd builds the `migr baseline` subcommand.
func newBaselineCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "baseline [name]",
		Short: "Write one migration that creates this database's schema, and record it as applied",
		Long: "Adopts a database migr has never run against. Reads its live schema, writes the one\n" +
			"migration that creates it -- in the configured language, through the writer migr create\n" +
			"uses -- and records that migration as applied without running it, once the migration,\n" +
			"asked what it does, is shown to describe exactly the schema the database holds.\n\n" +
			"It needs a project with no migrations yet and a database with no migr history, and\n" +
			"refuses a database holding anything no operation expresses, naming each thing: a\n" +
			"baseline that left it out would build something else on every fresh database.",
		Args: argsOf(cobra.MaximumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := defaultBaselineName
			if len(args) == 1 {
				name = args[0]
			}

			return runBaseline(cmd, opts, name)
		},
	}
}

// baselined is what migr baseline wrote and recorded, in the form --json reports it.
type baselined struct {
	// Database is the name migr.yaml holds the target under.
	Database string `json:"database"`
	// File is the path of the migration written.
	File string `json:"file"`
	// Version is that migration's version.
	Version string `json:"version"`
	// Operations are the operations it carries, in the order it carries them.
	Operations []ir.Kind `json:"operations"`
	// Batch is the batch its history row was written under.
	Batch int64 `json:"batch"`
}

// runBaseline writes the migration that creates the live schema, then records it as applied.
func runBaseline(cmd *cobra.Command, opts *options, name string) error {
	t, err := resolve(opts)
	if err != nil {
		return err
	}

	found, err := t.discovered(opts)
	if err != nil {
		return err
	}

	if len(found) > 0 {
		return NewExitError(ExitValidation, remedy.With(fmt.Errorf("%w (%s holds %d)", errProjectStarted,
			t.cfg.Migrations.Dir, len(found)), "use migr diff to write the migration that brings this database in line"))
	}

	m, err := claim(opts, t, name)
	if err != nil {
		return err
	}

	ops, err := baselineOperations(cmd.Context(), opts, t)
	if err != nil {
		return err
	}

	body, err := renderWith(t.cfg.Migrations.Language, m, ops, nil)
	if err != nil {
		return err
	}

	path, err := writeGenerated(opts, t, m, body)
	if err != nil {
		return err
	}

	adopted, err := adopt(cmd.Context(), opts, m)
	if err != nil {
		return errors.Join(err, unwrite(path))
	}

	return writeResult(cmd.OutOrStdout(), opts, baselined{Database: t.name, File: path, Version: m.Version,
		Operations: kindNames(ops), Batch: adopted.Batch})
}

// baselineOperations reads the live schema and closes the gap from nothing to it, refusing what no operation expresses.
func baselineOperations(ctx context.Context, opts *options, t *target) (ir.Operations, error) {
	s, err := t.connect(ctx, opts)
	if err != nil {
		return nil, err
	}

	ops, err := s.describeLive(ctx)

	return ops, errors.Join(err, s.close(context.WithoutCancel(ctx)))
}

// describeLive refuses a database migr already records, and returns the operations that build what it holds.
func (s *session) describeLive(ctx context.Context) (ir.Operations, error) {
	log, err := history.Read(ctx, s.conn.History())
	if err != nil {
		return nil, fmt.Errorf("reading the migration history: %w", err)
	}

	if len(log.Runs()) > 0 {
		return nil, remedy.With(errDatabaseRecorded,
			"use migr diff to write the migration that brings it in line with the migrations")
	}

	live, err := s.conn.Introspect(ctx)
	if err != nil {
		return nil, fmt.Errorf("reading the live schema: %w", err)
	}

	ops, refused := diff.Diff(schema.Snapshot{}, *live, diff.Renames{})
	if len(refused) > 0 {
		return nil, remedy.With(fmt.Errorf("%w, so a baseline would build something else on every fresh "+
			"database:\n  %s", errInexpressible, strings.Join(describedRefusals(refused), "\n  ")),
			"change or drop each object named, or adopt this database by writing its first migration by hand")
	}

	if len(ops) == 0 {
		return nil, remedy.With(errNothingToBaseline, "start the project with migr create instead")
	}

	return ops, nil
}

// adopt opens the project as it now stands, with the migration just written, and records that migration as applied.
func adopt(ctx context.Context, opts *options, m migration.Migration) (adopted engine.Adopted, err error) {
	s, err := open(ctx, opts, engine.Scope{})
	if err != nil {
		return engine.Adopted{}, err
	}

	defer func() {
		err = errors.Join(err, s.close(context.WithoutCancel(ctx)))
	}()

	adopted, err = engine.Adopt(ctx, s.conn, s.options, engine.Adoption{Version: m.Version, Reason: baselineReason,
		Gap: gapNames})
	if errors.Is(err, engine.ErrNotHeld) {
		err = remedy.Fallback(err, "the migration migr wrote, now removed, does not rebuild this database's "+
			"schema exactly, which is a bug in migr: report it, naming the operations above")
	}

	return adopted, err
}

// unwrite removes the migration a baseline wrote and could not record, since one left behind would run against the schema it describes.
func unwrite(path string) error {
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("removing %s, which was not recorded as applied and must not run: %w", path, err)
	}

	return nil
}

// String says what was written and that it was recorded without running.
func (b baselined) String() string {
	return fmt.Sprintf("wrote %s\n  %d operations: %s\nrecorded it as applied in %s (batch %d): the database "+
		"already holds it, so nothing ran\n", b.File, len(b.Operations), joinKinds(b.Operations), b.Database,
		b.Batch)
}
