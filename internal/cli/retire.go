package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/engine"
	"github.com/tosunlab/migr/internal/history"
	"github.com/tosunlab/migr/internal/migration"
	"github.com/tosunlab/migr/internal/remedy"
)

// errNothingRetired marks a retirement asked of a migration that keeps no original to drop.
var errNothingRetired = errors.New("this migration keeps no retired original")

// errDryRunAlone marks --dry-run given without the version of the original it would drop.
var errDryRunAlone = errors.New("--dry-run previews one drop, so it needs the VERSION of the retired original")

// newRetireCmd builds the `migr retire` subcommand.
func newRetireCmd(opts *options) *cobra.Command {
	var dryRun bool

	cmd := &cobra.Command{
		Use:   "retire [VERSION]",
		Short: "List the originals shadow-table cutovers kept, or drop one",
		Long: "Lists every table a shadow-table migration's cutover kept under its retired name, with its\n" +
			"size and how long ago it was cut over. VERSION drops that migration's retired original under\n" +
			"the migration lock and forgets its shadow-table state; --dry-run prints the drop and runs\n" +
			"nothing. The original is kept so a bad cutover can be undone by hand, so retire it once the\n" +
			"new table has proven itself.",
		Args: argsOf(cobra.MaximumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			version := ""
			if len(args) == 1 {
				version = args[0]
			}

			return runRetire(cmd, opts, version, dryRun)
		},
	}

	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "print the statements the drop would run, and run none")

	return cmd
}

// retiredRow is one original a cutover kept, and what it holds.
type retiredRow struct {
	// Version is the migration whose cutover kept it.
	Version string `json:"version"`
	// File is the filename that migration was found in, empty where no file carries the version.
	File string `json:"file,omitempty"`
	// Table is the table the migration changed, which the copy now is.
	Table string `json:"table"`
	// Retired is the name the original is kept under.
	Retired string `json:"retired"`
	// Bytes is what the original holds, absent where it could not be read or the original is gone.
	Bytes *int64 `json:"bytes,omitempty"`
	// SizeUnknown says why the size could not be read, empty where it was.
	SizeUnknown string `json:"size_unknown,omitempty"`
	// Gone reports an original something else already dropped, whose state alone is left to clear.
	Gone bool `json:"gone,omitempty"`
	// CutOverAt is when the cutover kept it.
	CutOverAt time.Time `json:"cut_over_at"`
	// age is how long ago that was, for the text rendering alone.
	age time.Duration
}

// retiredDrop is the retirement this invocation ran, or previewed.
type retiredDrop struct {
	// Version is the migration whose original was dropped.
	Version string `json:"version"`
	// File is the filename it was found in.
	File string `json:"file,omitempty"`
	// Table is the table the migration changed.
	Table string `json:"table"`
	// Dropped is the retired original's name.
	Dropped string `json:"dropped"`
	// Bytes is what it held before the drop, absent where that could not be read.
	Bytes *int64 `json:"bytes,omitempty"`
	// Statements are what the drop ran, or would run.
	Statements []string `json:"statements"`
	// DryRun reports a drop that ran nothing.
	DryRun bool `json:"dry_run,omitempty"`
}

// retireReport is what migr retire found kept, and what it dropped where it was asked to.
type retireReport struct {
	// Database is the name migr.yaml holds the target under.
	Database string `json:"database"`
	// Retired are the originals kept after this invocation, oldest cutover first.
	Retired []retiredRow `json:"retired"`
	// Dropped is the retirement run or previewed, absent where none was asked for.
	Dropped *retiredDrop `json:"dropped,omitempty"`
}

// runRetire lists the originals cutovers kept, and drops one where a version is given.
func runRetire(cmd *cobra.Command, opts *options, version string, dryRun bool) (err error) {
	if dryRun && version == "" {
		return NewExitError(ExitValidation, remedy.With(errDryRunAlone,
			"run migr retire to list them, then migr retire VERSION --dry-run"))
	}

	t, err := resolve(opts)
	if err != nil {
		return err
	}

	found, files, err := t.files(opts)
	if err != nil {
		return err
	}

	s, err := t.connect(cmd.Context(), opts)
	if err != nil {
		return err
	}

	defer func() {
		err = errors.Join(err, s.close(context.WithoutCancel(cmd.Context())))
	}()

	if files, _, err = s.declaredFiles(cmd.Context(), t, opts, found, files); err != nil {
		return err
	}

	s.options.Migrations, s.options.Clock = files, opts.clock

	report, err := s.retirees(cmd.Context(), found, opts.clock())
	if err != nil {
		return err
	}

	if version != "" {
		if report.Dropped, err = s.retire(cmd.Context(), found, report, version, dryRun); err != nil {
			return err
		}

		if report, err = s.retireesAfter(cmd.Context(), found, opts.clock(), report.Dropped); err != nil {
			return err
		}
	}

	return writeResult(cmd.OutOrStdout(), opts, report)
}

// retireesAfter reads what is kept once a drop ran, carrying the drop into the report.
func (s *session) retireesAfter(ctx context.Context, found []migration.Migration, now time.Time,
	dropped *retiredDrop) (retireReport, error) {
	report, err := s.retirees(ctx, found, now)
	report.Dropped = dropped

	return report, err
}

// retirees reads every original a cutover kept, and what each holds.
func (s *session) retirees(ctx context.Context, found []migration.Migration, now time.Time) (retireReport, error) {
	states, err := history.ReadShadows(ctx, s.conn.History())
	if err != nil {
		return retireReport{}, err
	}

	report := retireReport{Database: s.database, Retired: []retiredRow{}}

	for _, state := range states {
		if state.Stage != history.StageCutOver {
			continue
		}

		row := retiredRow{Version: state.Version, File: fileOf(found, state.Version), Table: state.Table,
			Retired: state.Retired, CutOverAt: state.UpdatedAt.UTC(), age: max(now.Sub(state.UpdatedAt), 0)}
		row.Bytes, row.SizeUnknown, row.Gone = s.sizeOf(ctx, state.Retired)
		report.Retired = append(report.Retired, row)
	}

	return report, nil
}

// sizeOf reads what a table holds where the session can say, and why not where it cannot.
func (s *session) sizeOf(ctx context.Context, table string) (*int64, string, bool) {
	sizer, sizes := driver.As[driver.Sizer](s.conn)
	if !sizes {
		return nil, "this driver cannot read a table's size", false
	}

	bytes, exists, err := sizer.TableSize(ctx, table)

	switch {
	case !exists && err == nil:
		return nil, "", true
	case err != nil:
		return nil, err.Error(), false
	default:
		return &bytes, "", false
	}
}

// retire drops the original one listed migration kept, or says why it keeps none.
func (s *session) retire(ctx context.Context, found []migration.Migration, report retireReport, version string,
	dryRun bool) (*retiredDrop, error) {
	row, listed := findRetired(report, version)
	if !listed {
		return nil, s.nothingRetiredError(ctx, found, version)
	}

	retired, err := engine.Retire(ctx, s.conn, s.options, engine.Retirement{Version: version, DryRun: dryRun})
	if err != nil {
		return nil, err
	}

	drop := &retiredDrop{Version: retired.Version, File: row.File, Table: retired.Table, Dropped: retired.Dropped,
		Bytes: row.Bytes, Statements: []string{}, DryRun: retired.DryRun}
	for _, stmt := range retired.Statements {
		drop.Statements = append(drop.Statements, stmt.SQL)
	}

	return drop, nil
}

// nothingRetiredError refuses a retirement of a migration with no original kept: a typo, a cutover not yet made, or one already retired.
func (s *session) nothingRetiredError(ctx context.Context, found []migration.Migration, version string) error {
	states, err := history.ReadShadows(ctx, s.conn.History())
	if err != nil {
		return err
	}

	if state, waiting := history.FindShadow(states, version); waiting {
		return NewExitError(ExitRuntime, remedy.With(fmt.Errorf("%w: %s has not cut over -- its shadow "+
			"table %s is at the %s stage and its original %s is still the table", errNothingRetired, version,
			state.Shadow, state.Stage, state.Table), "migr cutover lists it; confirm its cutover there first"))
	}

	if fileOf(found, version) == "" {
		return NewExitError(ExitValidation, remedy.With(fmt.Errorf("%w: no migration carries the version %s",
			errNothingRetired, version), "run migr retire to list every original a cutover kept"))
	}

	return NewExitError(ExitRuntime, remedy.With(fmt.Errorf("%w: %s did not run through a shadow table, or "+
		"its original is already retired", errNothingRetired, version),
		"run migr retire to list every original a cutover kept"))
}

// findRetired returns the listed original a migration's cutover kept, where it is listed at all.
func findRetired(report retireReport, version string) (retiredRow, bool) {
	for _, row := range report.Retired {
		if row.Version == version {
			return row, true
		}
	}

	return retiredRow{}, false
}

// fileOf names the file that carries a version, empty where none does.
func fileOf(found []migration.Migration, version string) string {
	for _, m := range found {
		if m.Version == version {
			return describeFile(m)
		}
	}

	return ""
}

// String renders the drop where one was asked for, then every original still kept.
func (r retireReport) String() string {
	var b strings.Builder

	if r.Dropped != nil {
		writeDropped(&b, r.Dropped)
	}

	if len(r.Retired) == 0 {
		fmt.Fprintf(&b, "database %q: no original is kept by a shadow-table cutover\n", r.Database)

		return b.String()
	}

	fmt.Fprintf(&b, "database %q: %d original(s) kept by a shadow-table cutover\n", r.Database, len(r.Retired))

	for _, row := range r.Retired {
		fmt.Fprintf(&b, "  %s  %s kept as %s  %s  cut over %s ago\n", nameOfRetired(row), row.Table, row.Retired,
			describeRetiredSize(row), roundedSeconds(row.age))
	}

	b.WriteString("next: migr retire VERSION drops one, once its new table has proven itself\n")

	return b.String()
}

// writeDropped says what a retirement dropped, or would drop, and the statements that do it.
func writeDropped(b *strings.Builder, d *retiredDrop) {
	verb := "dropped"
	if d.DryRun {
		verb = "would drop"
	}

	size := ""
	if d.Bytes != nil {
		size = " (" + sizeOf(*d.Bytes) + ")"
	}

	fmt.Fprintf(b, "%s %s, the original of %s that %s kept%s\n", verb, d.Dropped, d.Table,
		orVersion(d.File, d.Version), size)

	for _, stmt := range d.Statements {
		fmt.Fprintf(b, "  %s\n", stmt)
	}

	if d.DryRun {
		b.WriteString("nothing ran: --dry-run\n")
	}
}

// nameOfRetired names a kept original by its migration's file, falling back to its version.
func nameOfRetired(row retiredRow) string {
	return orVersion(row.File, row.Version)
}

// orVersion is a file's name where one carries the version, else the version itself.
func orVersion(file, version string) string {
	if file != "" {
		return file
	}

	return version
}

// describeRetiredSize says what a kept original holds, that it is gone, or why its size is unknown.
func describeRetiredSize(row retiredRow) string {
	switch {
	case row.Gone:
		return "already dropped (retiring it clears its state)"
	case row.Bytes != nil:
		return sizeOf(*row.Bytes)
	default:
		return "size unknown: " + row.SizeUnknown
	}
}
