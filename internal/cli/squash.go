package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/tosunlab/migr/internal/diff"
	"github.com/tosunlab/migr/internal/engine"
	"github.com/tosunlab/migr/internal/fold"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/migration"
	"github.com/tosunlab/migr/internal/remedy"
	"github.com/tosunlab/migr/internal/schema"
)

// defaultSquashName is what a squash migration is called when the invocation names nothing.
const defaultSquashName = "squash"

// errNoSquashTarget marks a squash asked for without the newest migration it folds in.
var errNoSquashTarget = errors.New("--to names the newest migration the squash folds in, and is required")

// errNothingToSquash marks a squash that would fold fewer than two migrations into one.
var errNothingToSquash = errors.New("a squash folds two or more migrations into one")

// errNotAPrefix marks a squash whose migrations are not the first ones the run order names.
var errNotAPrefix = errors.New("a squash folds the migrations that run first, and these do not")

// errSplitsAChange marks a squash that would fold in some steps of a phased change and leave the rest.
var errSplitsAChange = errors.New("a squash would fold in some steps of a change and leave the rest out")

// errFoldsToNothing marks migrations whose effects cancel out, which no migration can carry.
var errFoldsToNothing = errors.New("these migrations leave no schema behind, so a squash would carry nothing")

// errNoSquashVersion marks a squash whose version, a second after what it folds in, a migration already carries.
var errNoSquashVersion = errors.New("there is no version left for this squash")

// errSquashNotRebuilt marks a squash migr wrote that does not rebuild what it folded in.
var errSquashNotRebuilt = errors.New("the squash migr wrote does not rebuild what it folded in")

// newSquashCmd builds the `migr squash` subcommand.
func newSquashCmd(opts *options) *cobra.Command {
	var to string

	cmd := &cobra.Command{
		Use:   "squash --to VERSION [name]",
		Short: "Fold the migrations up to VERSION into one",
		Long: "Folds every migration up to and including VERSION into one migration that builds the schema\n" +
			"they describe, written in the configured language one second after VERSION, and deletes the\n" +
			"files it folded in. The squash declares the versions it replaces, so every database\n" +
			"reconciles: one that ran all of them counts the squash as applied, and migr up records it;\n" +
			"a fresh one runs the squash; one that ran only some of them is refused until it runs the\n" +
			"rest with the release before the squash.\n\n" +
			"A squash rebuilds schema only: data operations in the migrations it folds in are left out,\n" +
			"since a fresh database has no rows for them to change. Each file deleted is in version\n" +
			"control, and the squash is checked to rebuild exactly what they built before it is kept.",
		Args: argsOf(cobra.MaximumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := defaultSquashName
			if len(args) == 1 {
				name = args[0]
			}

			return runSquash(cmd, opts, to, name)
		},
	}

	cmd.Flags().StringVar(&to, "to", "", "the version of the newest migration to fold in")

	return cmd
}

// squashed is what migr squash wrote and deleted, in the form --json reports it.
type squashed struct {
	// File is the path of the squash written.
	File string `json:"file"`
	// Version is the squash's version.
	Version string `json:"version"`
	// Replaces are the versions it folded in, which it declares.
	Replaces []string `json:"replaces"`
	// Removed are the files it folded in and deleted.
	Removed []string `json:"removed"`
	// Operations are the operations it carries, in the order it carries them.
	Operations []ir.Kind `json:"operations"`
	// LeftOut is how many data operations the folded-in migrations held, which a squash does not carry.
	LeftOut int `json:"left_out_data_operations"`
}

// squashPlan is what a squash folds in and what it becomes, worked out before anything is written.
type squashPlan struct {
	// folded are the migrations it folds in, in run order.
	folded []migration.Migration
	// built is the schema they describe together.
	built schema.Snapshot
	// ops are the operations that build that schema from nothing.
	ops ir.Operations
	// leftOut is how many data operations they held.
	leftOut int
}

// replaces lists the versions the plan folds in, in version order.
func (p squashPlan) replaces() []string {
	versions := make([]string, 0, len(p.folded))
	for _, m := range p.folded {
		versions = append(versions, m.Version)
	}

	slices.Sort(versions)

	return versions
}

// runSquash plans the squash, writes it, deletes what it folded in, and puts everything back if the squash does not rebuild it.
func runSquash(cmd *cobra.Command, opts *options, to, name string) (err error) {
	if to == "" {
		return NewExitError(ExitValidation, remedy.With(errNoSquashTarget,
			"name the version of a migration migr status lists, as --to 20260727T153000"))
	}

	t, err := resolve(opts)
	if err != nil {
		return err
	}

	found, err := t.discovered(opts)
	if err != nil {
		return err
	}

	if !slices.ContainsFunc(found, func(m migration.Migration) bool { return m.Version == to }) {
		return NewExitError(ExitValidation, remedy.With(fmt.Errorf("--to %s: no migration carries that "+
			"version", to), "name the version of a migration migr status lists"))
	}

	if err := checkSquashVersion(found, to); err != nil {
		return err
	}

	m, err := claimAt(t, func(ext string) (migration.Migration, error) { return migration.Following(to, name, ext) })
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

	p, err := s.planSquash(cmd.Context(), t, opts, found, to)
	if err != nil {
		return err
	}

	done, err := s.writeSquash(cmd.Context(), t, opts, m, p)
	if err != nil {
		return err
	}

	return writeResult(cmd.OutOrStdout(), opts, done)
}

// checkSquashVersion refuses a squash whose version, a second after to, another migration already carries.
func checkSquashVersion(found []migration.Migration, to string) error {
	version, err := migration.NextVersion(to)
	if err != nil {
		return NewExitError(ExitValidation, err)
	}

	next := slices.IndexFunc(found, func(other migration.Migration) bool { return other.Version == version })
	if next < 0 {
		return nil
	}

	return NewExitError(ExitValidation, remedy.With(fmt.Errorf("%w: a squash takes the version a second after "+
		"the newest migration it folds in, and %s already carries %s", errNoSquashVersion,
		found[next].Filename(), version), "fold that migration in too, with --to "+version+
		", or stop at the one before "+to))
}

// planSquash starts what reads the migrations, finds the ones a squash through to folds in, and folds them.
func (s *session) planSquash(ctx context.Context, t *target, opts *options, found []migration.Migration,
	to string) (squashPlan, error) {
	read, err := t.sources(ctx, opts, s.conn, found)
	if err != nil {
		return squashPlan{}, err
	}

	s.stop = read.stop

	ordered, err := overlaid(opts, found, read.declared)
	if err != nil {
		return squashPlan{}, err
	}

	folded, err := runFirst(ordered, to)
	if err != nil {
		return squashPlan{}, NewExitError(ExitValidation, err)
	}

	if err := wholeChanges(folded, ordered[len(folded):], read.phases); err != nil {
		return squashPlan{}, NewExitError(ExitValidation, err)
	}

	built, leftOut, err := foldSquashed(ctx, read.source, folded)
	if err != nil {
		return squashPlan{}, err
	}

	ops, refused := diff.Diff(schema.Snapshot{}, built, diff.Renames{})
	if len(refused) > 0 {
		return squashPlan{}, NewExitError(ExitValidation, remedy.With(fmt.Errorf("the schema these migrations "+
			"build holds what no operation expresses:\n  %s", strings.Join(describedRefusals(refused), "\n  ")),
			"squash up to a migration before the one that builds it"))
	}

	if len(ops) == 0 {
		return squashPlan{}, NewExitError(ExitValidation, remedy.With(errFoldsToNothing,
			"delete the migrations instead, once every database has run them"))
	}

	return squashPlan{folded: folded, built: built, ops: ops, leftOut: leftOut}, nil
}

// runFirst returns the migrations the run order names up to and including to, refusing fewer than two or an interleaved order.
func runFirst(ordered []migration.Migration, to string) ([]migration.Migration, error) {
	at := slices.IndexFunc(ordered, func(m migration.Migration) bool { return m.Version == to })
	folded, rest := ordered[:at+1], ordered[at+1:]

	if len(folded) < 2 {
		return nil, remedy.With(fmt.Errorf("%w, and %s is the first migration", errNothingToSquash,
			ordered[at].Filename()), "name a later migration with --to")
	}

	for _, m := range folded {
		if m.Version > to {
			return nil, remedy.With(fmt.Errorf("%w: %s is newer than %s and runs before it, which a declared "+
				"dependency orders", errNotAPrefix, m.Filename(), to), "name it with --to, or a migration after it")
		}
	}

	for _, m := range rest {
		if m.Version < to {
			return nil, remedy.With(fmt.Errorf("%w: %s is older than %s and runs after it, which a declared "+
				"dependency orders", errNotAPrefix, m.Filename(), to), "name a migration it runs before with --to")
		}
	}

	return folded, nil
}

// wholeChanges refuses a squash that folds in a step of a phased change whose later steps it leaves behind.
func wholeChanges(folded, rest []migration.Migration, phases migration.Phases) error {
	for _, m := range folded {
		step, phased := phases[m.Version]
		if !phased {
			continue
		}

		for _, later := range rest {
			if other, also := phases[later.Version]; also && other.Change == step.Change {
				return remedy.With(fmt.Errorf("%w: %s is a step of %s, and so is %s, which comes after it",
					errSplitsAChange, m.Filename(), step.Change, later.Filename()),
					"name a migration after the change's last step with --to, or one before its first")
			}
		}
	}

	return nil
}

// foldSquashed asks each migration what it does and folds its schema forward, counting the data operations it leaves out.
func foldSquashed(ctx context.Context, src engine.Source, folded []migration.Migration) (schema.Snapshot, int, error) {
	var (
		held    schema.Snapshot
		leftOut int
	)

	for _, m := range folded {
		emitted, err := src.Emit(ctx, m, ir.Up, engine.ModePlan)
		if err != nil {
			return schema.Snapshot{}, 0, fmt.Errorf("%s: asking what it does: %w", m.Filename(), err)
		}

		next, refused := fold.Forward(held, emitted.Operations)
		if len(refused) > 0 {
			return schema.Snapshot{}, 0, unsquashable(m, refused)
		}

		for _, op := range emitted.Operations {
			if slices.Contains(ir.DataKinds(), op.Kind()) {
				leftOut++
			}
		}

		held = next
	}

	return held, leftOut, nil
}

// unsquashable says which migration a squash cannot fold in, and why.
func unsquashable(m migration.Migration, refused []fold.Refusal) error {
	lines := make([]string, 0, len(refused))
	for _, one := range refused {
		lines = append(lines, "  "+one.Describe())
	}

	return NewExitError(ExitValidation, remedy.With(fmt.Errorf("%s: a squash rebuilds the schema its "+
		"migrations describe, and what this one does cannot be read off it:\n%s", m.Filename(),
		strings.Join(lines, "\n")), "squash only migrations whose operations migr can read: every .sql "+
		"migration, and every raw operation, is one it cannot"))
}

// A squash is written, the files it folds in are deleted, and only then is it checked -- by starting a
// runtime over the project as it now stands, which is the only way to ask the written file what it
// declares and what it does. Anything short of the same declaration and the same schema puts every
// deleted file back and removes the squash, so a failed squash leaves the project as it found it.

// writeSquash writes the squash, deletes what it folded in, and checks the project as it now stands, undoing all of it on failure.
func (s *session) writeSquash(ctx context.Context, t *target, opts *options, m migration.Migration,
	p squashPlan) (squashed, error) {
	if err := s.end(ctx); err != nil {
		return squashed{}, err
	}

	s.stop = nil

	body, err := renderWith(t.cfg.Migrations.Language, m, p.ops, p.replaces())
	if err != nil {
		return squashed{}, NewExitError(ExitValidation, err)
	}

	path, err := writeGenerated(opts, t, m, body)
	if err != nil {
		return squashed{}, err
	}

	kept, err := removeFolded(t.cfg.Migrations.Dir, p.folded)
	if err == nil {
		err = s.checkSquash(ctx, t, opts, m, p)
	}

	if errors.Is(err, errSquashNotRebuilt) {
		err = remedy.Fallback(err, "every file is back as it was; the squash migr wrote does not rebuild them, "+
			"which is a bug in migr: report it, naming the operations above")
	}

	if err != nil {
		return squashed{}, errors.Join(err, restoreFolded(path, kept))
	}

	done := squashed{File: path, Version: m.Version, Replaces: p.replaces(), Operations: kindNames(p.ops),
		LeftOut: p.leftOut}
	for _, folded := range p.folded {
		done.Removed = append(done.Removed, folded.Filename())
	}

	return done, nil
}

// keptFile is a deleted file's bytes and permissions, which is everything putting it back takes.
type keptFile struct {
	// body is what the file held.
	body []byte
	// mode is the permissions it had.
	mode fs.FileMode
}

// removeFolded deletes every file a squash folded in, returning what each held so a failed squash can put them back.
func removeFolded(dir string, folded []migration.Migration) (map[string]keptFile, error) {
	kept := make(map[string]keptFile, len(folded))

	for _, m := range folded {
		path := filepath.Join(dir, m.Filename())

		info, err := os.Stat(path)
		if err != nil {
			return kept, fmt.Errorf("reading %s before deleting it: %w", path, err)
		}

		body, err := os.ReadFile(path)
		if err != nil {
			return kept, fmt.Errorf("reading %s before deleting it: %w", path, err)
		}

		if err := os.Remove(path); err != nil {
			return kept, fmt.Errorf("deleting %s, which the squash folded in: %w", path, err)
		}

		kept[path] = keptFile{body: body, mode: info.Mode().Perm()}
	}

	return kept, nil
}

// restoreFolded puts back every file a failed squash deleted and removes the squash itself.
func restoreFolded(squash string, kept map[string]keptFile) error {
	var failed []error

	for _, path := range slices.Sorted(maps.Keys(kept)) {
		if err := os.WriteFile(path, kept[path].body, kept[path].mode); err != nil {
			failed = append(failed, fmt.Errorf("restoring %s: %w", path, err))
		}
	}

	if err := os.Remove(squash); err != nil {
		failed = append(failed, fmt.Errorf("removing %s: %w", squash, err))
	}

	return errors.Join(failed...)
}

// checkSquash asks the project as it now stands what the squash declares and does, refusing any difference from the plan.
func (s *session) checkSquash(ctx context.Context, t *target, opts *options, m migration.Migration,
	p squashPlan) (err error) {
	found, err := t.discovered(opts)
	if err != nil {
		return err
	}

	read, err := t.sources(ctx, opts, s.conn, found)
	if err != nil {
		return err
	}

	defer func() { err = errors.Join(err, read.stop(context.WithoutCancel(ctx))) }()

	if declared := read.replaces[m.Version]; !slices.Equal(declared, p.replaces()) {
		return fmt.Errorf("%w: it declares it replaces %v, where it folded in %v", errSquashNotRebuilt, declared,
			p.replaces())
	}

	emitted, err := read.source.Emit(ctx, m, ir.Up, engine.ModePlan)
	if err != nil {
		return fmt.Errorf("%s: asking what it does: %w", m.Filename(), err)
	}

	rebuilt, refused := fold.Forward(schema.Snapshot{}, emitted.Operations)
	if len(refused) > 0 {
		return unsquashable(m, refused)
	}

	if gaps := gapNames(rebuilt, p.built); len(gaps) > 0 {
		return fmt.Errorf("%w: what it builds would still need %s", errSquashNotRebuilt, strings.Join(gaps, "; "))
	}

	return nil
}

// String says what was written, what was deleted, and how databases that ran the old migrations take it.
func (q squashed) String() string {
	var b strings.Builder

	fmt.Fprintf(&b, "wrote %s\n  %d operations: %s\n  replaces %d migrations, now deleted: %s\n", q.File,
		len(q.Operations), joinKinds(q.Operations), len(q.Removed), strings.Join(q.Removed, ", "))

	if q.LeftOut > 0 {
		fmt.Fprintf(&b, "  left out %d data operations: a fresh database has no rows for them to change\n",
			q.LeftOut)
	}

	b.WriteString("a database that ran all of them records the squash as applied on its next migr up; one " +
		"that ran only some is refused until it runs the rest with the release before this one\n")

	return b.String()
}
