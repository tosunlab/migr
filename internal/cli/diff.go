package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/tosunlab/migr/internal/config"
	"github.com/tosunlab/migr/internal/diff"
	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/engine"
	"github.com/tosunlab/migr/internal/fold"
	"github.com/tosunlab/migr/internal/history"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/migration"
	"github.com/tosunlab/migr/internal/remedy"
	"github.com/tosunlab/migr/internal/schema"
	"github.com/tosunlab/migr/internal/source/golang"
	"github.com/tosunlab/migr/internal/source/python"
	"github.com/tosunlab/migr/internal/source/typescript"
)

// defaultDiffName is what a generated migration is called when the invocation names nothing.
const defaultDiffName = "diff"

// errCheckNamed marks a name given to a check, which writes no migration to give it to.
var errCheckNamed = errors.New("--check writes no migration, so it takes no name")

// errSchemaDrifted marks a database whose schema is not the one its migrations describe.
var errSchemaDrifted = errors.New("this database's schema is not the one its migrations describe")

// newDiffCmd builds the `migr diff` subcommand.
func newDiffCmd(opts *options) *cobra.Command {
	var check, fromSchema bool

	cmd := &cobra.Command{
		Use:   "diff [name]",
		Short: "Write the migration that closes the gap between this database and the migrations",
		Long: "Reads the live schema, folds every migration forward into the schema they describe,\n" +
			"and writes the migration that closes the gap between the two — in the configured\n" +
			"language, through the same writer `migr create` uses.\n\n" +
			"It takes the migration lock to read, releases it before asking anything, and changes\n" +
			"no database. It requires a settled, fully-migrated database: a diff against a project\n" +
			"half of whose migrations have not run would propose everything they do.\n\n" +
			"--check writes nothing and asks nothing: it prints the gap and exits 4 where there is\n" +
			"one, 0 where the database holds exactly what the migrations describe -- a drift check\n" +
			"for CI or cron.\n\n" +
			"--from-schema compares the migrations with the schema declared in schema.dir instead of a\n" +
			"database, and opens none: it writes the migration that takes the migrations to the\n" +
			"declared schema, and with --check exits 4 where they do not describe it yet.",
		Args: argsOf(cobra.MaximumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			if check && len(args) > 0 {
				return NewExitError(ExitValidation, remedy.With(errCheckNamed, "run migr diff --check alone"))
			}

			switch {
			case fromSchema:
				return runFromSchema(cmd, opts, nameOf(args), check)
			case check:
				return runDiffCheck(cmd, opts)
			}

			return runDiff(cmd, opts, nameOf(args))
		},
	}

	cmd.Flags().BoolVar(&check, "check", false,
		"write nothing: print the gap, and exit 4 where the database has drifted from the migrations")
	cmd.Flags().BoolVar(&fromSchema, "from-schema", false,
		"compare the migrations with the schema declared in schema.dir, opening no database")

	return cmd
}

// runDiffCheck reads both schemas as a diff does and reports the gap between them, writing nothing.
func runDiffCheck(cmd *cobra.Command, opts *options) (err error) {
	t, err := resolve(opts)
	if err != nil {
		return err
	}

	found, err := t.discovered(opts)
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

	read, err := s.readable(cmd.Context(), t, opts, found)
	if err != nil {
		return err
	}

	live, desired, err := s.schemas(cmd.Context(), opts, read)
	if err != nil {
		return err
	}

	return reportGap(cmd, opts, t, written{live: live, desired: desired}, againstDatabase)
}

// reportGap prints the gap between two schemas and exits 4 where there is one, naming what the migrations were compared with.
func reportGap(cmd *cobra.Command, opts *options, t *target, w written, against string) error {
	report, err := checkGap(t.name, w, against)
	if err != nil {
		return err
	}

	if err := writeResult(cmd.OutOrStdout(), opts, report); err != nil {
		return err
	}

	switch {
	case !report.Drifted:
		return nil
	case against == againstSchema:
		return NewExitError(ExitDrift, remedy.With(errSchemaNotDescribed, "run migr diff --from-schema to "+
			"write the migration that takes the migrations to the declared schema"))
	}

	return NewExitError(ExitDrift, remedy.With(errSchemaDrifted, "find what changed the database outside "+
		"the migrations; migr diff writes the migration that closes the gap, if the change is to stay"))
}

// A check confirms no rename, since nothing is there to ask: a renamed object is the drop and the
// create the differ proposes for it, which is still a gap, and the likely renames are named beside
// it so the person reading the report can tell the two apart.

// checkGap closes the gap on paper, confirming no rename, and reports it.
func checkGap(database string, w written, against string) (driftCheck, error) {
	ops, refused := schemaGap(w.live, w.desired)

	encoded, err := ir.Marshal(ops)
	if err != nil {
		return driftCheck{}, fmt.Errorf("encoding the operations that would close the gap: %w", err)
	}

	report := driftCheck{Database: database, Against: against, Drifted: len(ops)+len(refused) > 0, IR: encoded,
		Operations: []gapOperation{}, Unmatched: unmatchedOf(w, diff.Renames{}),
		Refusals: describedRefusals(refused)}

	for _, op := range ops {
		report.Operations = append(report.Operations, gapOperation{Kind: op.Kind(), Subject: engine.Subject(op)})
	}

	return report, nil
}

// schemaGap is every operation and refusal between a live schema and the one migrations describe, confirming no rename.
func schemaGap(live, desired schema.Snapshot) (ir.Operations, []diff.Refusal) {
	return diff.Diff(live, fold.Comparable(live, desired), diff.Renames{})
}

// gapNames names each difference schemaGap finds, the way a drift check lists them.
func gapNames(live, desired schema.Snapshot) []string {
	ops, refused := schemaGap(live, desired)

	names := describedRefusals(refused)
	for _, op := range ops {
		names = append(names, string(op.Kind())+" "+engine.Subject(op))
	}

	return names
}

// gapOperation is one operation the gap would take to close, named the way a person reads it.
type gapOperation struct {
	// Kind is what the operation does.
	Kind ir.Kind `json:"kind"`
	// Subject is what it does it to: a table, a column as table.column, or a constraint's name.
	Subject string `json:"subject"`
}

// driftCheck is what migr diff --check found between the database and its migrations, in the form --json reports it.
type driftCheck struct {
	// Database is the name migr.yaml holds the target under.
	Database string `json:"database"`
	// Against is what the migrations were compared with: the database, or the declared schema.
	Against string `json:"against"`
	// Drifted reports a gap: operations that would close it, or differences no operation expresses.
	Drifted bool `json:"drifted"`
	// Operations are what closing the gap takes, in the order a generated migration would carry them.
	Operations []gapOperation `json:"operations"`
	// IR is those operations as the IR a generated migration would emit.
	IR json.RawMessage `json:"ir"`
	// Unmatched names every likely rename, each of which the operations carry as a drop and a create.
	Unmatched []string `json:"unmatched,omitempty"`
	// Refusals are the differences no operation expresses, which are drift no migration can close.
	Refusals []string `json:"refusals,omitempty"`
}

// String renders the gap, or says there is none.
func (c driftCheck) String() string {
	var out strings.Builder

	settled, drifted := c.Database+" holds exactly the schema the migrations describe",
		c.Database+" has drifted from the schema the migrations describe"
	if c.Against == againstSchema {
		settled, drifted = "the migrations describe exactly the declared schema",
			"the declared schema is not the one the migrations describe"
	}

	if !c.Drifted {
		fmt.Fprintln(&out, settled)

		return out.String()
	}

	fmt.Fprintln(&out, drifted)

	if len(c.Operations) > 0 {
		fmt.Fprintf(&out, "\nclosing the gap takes %d %s:\n", len(c.Operations),
			plural(len(c.Operations), "operation", "operations"))

		for _, op := range c.Operations {
			fmt.Fprintf(&out, "  %s  %s\n", op.Kind, op.Subject)
		}
	}

	if len(c.Unmatched) > 0 {
		fmt.Fprintf(&out, "\n%d likely %s, each above as a drop and a create:\n", len(c.Unmatched),
			plural(len(c.Unmatched), "rename", "renames"))

		for _, one := range c.Unmatched {
			fmt.Fprintf(&out, "  ~ %s\n", one)
		}
	}

	if len(c.Refusals) > 0 {
		fmt.Fprintf(&out, "\n%d %s no operation expresses:\n", len(c.Refusals),
			plural(len(c.Refusals), "difference", "differences"))

		for _, one := range c.Refusals {
			fmt.Fprintf(&out, "  × %s\n", one)
		}
	}

	return out.String()
}

// nameOf reads the name a generated migration is given, which the invocation may leave to default.
func nameOf(args []string) string {
	if len(args) == 0 {
		return defaultDiffName
	}

	return args[0]
}

// The whole command in the order it does it: read under the lock, release, then compute, ask, and
// write. A rename prompt waits on a person, and holding the migration lock across that would block
// every other migr run on the database for as long as they took to answer -- so the lock covers
// reading and not asking. A report takes no lock at all and this is not a report: it
// persists its answer into a file, so the answer has to be about a database nobody is changing.

// runDiff writes the migration that closes the gap between the live schema and the migrations.
func runDiff(cmd *cobra.Command, opts *options, name string) (err error) {
	t, err := resolve(opts)
	if err != nil {
		return err
	}

	target, err := claim(opts, t, name)
	if err != nil {
		return err
	}

	found, err := t.discovered(opts)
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

	read, err := s.readable(cmd.Context(), t, opts, found)
	if err != nil {
		return err
	}

	live, desired, err := s.schemas(cmd.Context(), opts, read)
	if err != nil {
		return err
	}

	return writeDiff(cmd, opts, t, written{live: live, desired: desired, file: target}, againstDatabase)
}

// The file is named and claimed before anything connects, so a name the grammar refuses and a
// version another migration already holds are both caught before a database is opened and before
// anybody is asked anything -- rather than after an operator has spent time at a prompt.

// claim names the migration this run will write and refuses it now rather than after the prompt.
func claim(opts *options, t *target, name string) (migration.Migration, error) {
	return claimAt(t, func(ext string) (migration.Migration, error) {
		return migration.New(opts.clock(), name, ext)
	})
}

// claimAt claims the file a generated migration is written to, at the version the build function gives it.
func claimAt(t *target, build func(ext string) (migration.Migration, error)) (migration.Migration, error) {
	tmpl, err := templateFor(t.cfg.Migrations.Language)
	if err != nil {
		return migration.Migration{}, NewExitError(ExitValidation, err)
	}

	if _, known := renderers[t.cfg.Migrations.Language]; !known {
		return migration.Migration{}, NewExitError(ExitValidation,
			unwritableLanguage(t.cfg.Migrations.Language))
	}

	m, err := build(tmpl.ext)
	if err != nil {
		return migration.Migration{}, NewExitError(ExitValidation, remedy.With(err, "name it in lowercase words joined by underscores, as add_users"))
	}

	if err := checkUnclaimed(t.cfg.Migrations.Dir, m.Version); err != nil {
		return migration.Migration{}, err
	}

	return m, nil
}

// This command wires itself rather than going through attach, because it needs the migrations in
// run order as migrations and attach keeps only the hashed form -- history.File exposes no version
// on purpose, so that a pre-hashed slice cannot be permuted from here (M7-T11).

// readable is everything this command needs from the migrations: what reads them, and in what order.
type readable struct {
	// source is what each migration is asked through, which is a runtime for every language but sql.
	source engine.Source
	// ordered is the sequence the declarations and the timestamps together name.
	ordered []migration.Migration
	// files are the same migrations hashed, which is what reconciliation is given.
	files []history.File
}

// readable starts what reads this project's migrations and settles the order they fold in.
func (s *session) readable(ctx context.Context, t *target, opts *options,
	found []migration.Migration) (readable, error) {
	read, err := t.sources(ctx, opts, s.conn, found)
	if err != nil {
		return readable{}, err
	}

	s.stop = read.stop

	ordered, err := overlaid(opts, found, read.declared)
	if err != nil {
		return readable{}, err
	}

	files, err := hashed(t.fsys, ordered, read.replaces)
	if err != nil {
		return readable{}, err
	}

	return readable{source: read.source, ordered: ordered, files: files}, nil
}

// written is what one invocation of this command is working from, once the database has been read.
type written struct {
	// live is the schema the database holds, as this driver read it.
	live schema.Snapshot
	// desired is the schema every migration folded forward describes.
	desired schema.Snapshot
	// file is the migration this run will write, named and claimed before anything connected.
	file migration.Migration
}

// schemas reads the live schema and the one the migrations describe, under the lock and then not.
func (s *session) schemas(ctx context.Context, opts *options,
	read readable) (schema.Snapshot, schema.Snapshot, error) {
	unlock, err := s.conn.Lock(ctx)
	if err != nil {
		if errors.Is(err, driver.ErrLockTimeout) {
			err = remedy.Fallback(err, driver.LockWaitNext)
		}

		return schema.Snapshot{}, schema.Snapshot{}, err
	}

	live, desired, err := s.readSchemas(ctx, opts, read)

	return live, desired, errors.Join(err, unlock(context.WithoutCancel(ctx)))
}

// read folds the migrations forward and introspects the database, both while the lock is held.
func (s *session) readSchemas(ctx context.Context, opts *options,
	read readable) (schema.Snapshot, schema.Snapshot, error) {
	if err := s.checkSettled(ctx, read.files); err != nil {
		return schema.Snapshot{}, schema.Snapshot{}, err
	}

	live, err := s.conn.Introspect(ctx)
	if err != nil {
		return schema.Snapshot{}, schema.Snapshot{}, fmt.Errorf("reading the live schema: %w", err)
	}

	desired, err := projectOf(ctx, read)
	if err != nil {
		return schema.Snapshot{}, schema.Snapshot{}, err
	}

	opts.log.Info("read both schemas", "live_tables", len(live.Tables),
		"desired_tables", len(desired.Tables))

	return *live, desired, nil
}

// A desired schema folded from every migration is the schema the database should have once they have
// all run, so a diff over a half-migrated project would propose everything the pending ones do and
// then duplicate them. Exit 1 rather than 2 throughout: the same command line succeeds once migr up
// has run, so it is the world that is not ready.

// checkSettled refuses a database the migrations do not already describe, naming what is unsettled.
func (s *session) checkSettled(ctx context.Context, files []history.File) error {
	report, err := s.reconcile(ctx, files)
	if err != nil {
		return err
	}

	return checkStates(report)
}

// checkStates refuses every state but applied, since each of them means a different answer is wrong.
func checkStates(report history.Report) error {
	resolved, present := report.Resolved()
	if !present {
		return remedy.With(fmt.Errorf("this database is not the one the migrations describe -- nothing "+
			"says which of them it already holds, and a diff folds every migration forward: %w",
			history.ErrNoTable),
			"run migr up first, which creates the history table and applies every migration")
	}

	unsettled := map[history.State][]string{}

	for _, one := range resolved {
		if one.State != history.StateApplied {
			unsettled[one.State] = append(unsettled[one.State], describeUnsettled(one))
		}
	}

	for _, state := range history.States() {
		if named := unsettled[state]; len(named) > 0 {
			return unsettledError(state, named)
		}
	}

	return nil
}

// describeUnsettled names one unsettled migration, by its file where there is one and by version otherwise.
func describeUnsettled(one history.Status) string {
	if name := one.Migration.Filename(); name != "" {
		return name
	}

	return one.Version
}

// unsettledError says which migrations are not applied, and what to do about each state.
func unsettledError(state history.State, named []string) error {
	return remedy.With(fmt.Errorf("this database is not the one the migrations describe: %d %s (%s), "+
		"and a diff folds every migration forward, so it reads only a database they have all run "+
		"against", len(named), state, strings.Join(named, ", ")), nextFor(state))
}

// nextFor names what settles each state, which a diff and a seed both need before they run.
func nextFor(state history.State) string {
	switch state {
	case history.StatePending:
		return "run migr up first"
	case history.StateMissing:
		return "restore the file of each migration named from version control, then run the command again"
	case history.StateDrifted:
		return "restore each file named to the bytes that were applied, and make the change in a new " +
			"migration"
	case history.StateDirty:
		return "settle the migration with migr resolve first: a database between states holds no " +
			"schema a migration describes"
	case history.StateWaiting:
		return "confirm the shadow-table migration with migr cutover --confirm and let migr up swap it " +
			"in, or abandon it with migr resolve --rolled-back"
	case history.StatePartial:
		return "run migr up with the release before the squash, so the database runs every migration it " +
			"folded in"
	case history.StateApplied:
		return ""
	default:
		return ""
	}
}

// projectOf folds every migration's up operations forward, which is the schema the project describes.
func projectOf(ctx context.Context, read readable) (schema.Snapshot, error) {
	var held schema.Snapshot

	for _, m := range read.ordered {
		emitted, err := read.source.Emit(ctx, m, ir.Up, engine.ModePlan)
		if err != nil {
			return schema.Snapshot{}, fmt.Errorf("%s: asking what it does: %w",
				m.Filename(), err)
		}

		folded, refused := fold.Forward(held, emitted.Operations)
		if len(refused) > 0 {
			return schema.Snapshot{}, unfoldableError(m, refused)
		}

		held = folded
	}

	return held, nil
}

// A project whose migrations cannot be folded is refused whole rather than diffed against a partial
// projection, because a desired schema missing whatever a statement built is one whose diff proposes
// dropping it. That makes migr diff unavailable to the .sql format, by the same property that
// already costs that format its derived down and its capability checks: every statement in one is
// ir.Raw, whose effect on the schema nothing can read.

// unfoldableError says which migration cannot be folded and why that ends the whole command.
func unfoldableError(m migration.Migration, refused []fold.Refusal) error {
	lines := make([]string, 0, len(refused))
	for _, one := range refused {
		lines = append(lines, "  "+one.Describe())
	}

	return NewExitError(ExitValidation, remedy.With(fmt.Errorf("%s: what the migrations describe cannot be "+
		"read off them, so there is nothing to compare this database against:\n%s\n\nA migration "+
		"whose effect migr cannot read leaves every schema after it unknowable, and diffing "+
		"against a partial reading would propose dropping whatever it built. Every .sql "+
		"migration is one of these", m.Filename(), strings.Join(lines, "\n")),
		"write the change in "+proseLanguages(renderable(), "or")+", whose operations migr can read, "+
			"if this project is to be diffed"))
}

// writeDiff asks about the renames, closes the gap, and writes the migration that does it.
func writeDiff(cmd *cobra.Command, opts *options, t *target, w written, against string) error {
	confirmed, err := confirmations(cmd, opts, w)
	if err != nil {
		return err
	}

	desired := fold.Comparable(diff.Renamed(w.live, w.desired, confirmed), w.desired)
	ops, refused := diff.Diff(w.live, desired, confirmed)

	result, err := generate(opts, t, w, ops, refused, confirmed)
	result.Against = against
	if err != nil {
		return err
	}

	return writeResult(cmd.OutOrStdout(), opts, result)
}

// A document on stdout and a prompt on stdout cannot both be stdout, and --json puts JSON logs on
// stderr too, so there is nowhere to ask. So a --json run does not ask: every candidate is reported
// unconfirmed, and a rename arrives as the drop and the create invariant #7 then gates -- which is
// the safe side, and is what ConfirmRenames's own default already is. Refusing outright would make
// this command unusable from the one place a JSON document is for.

// confirmations asks about every likely rename, and asks nothing at all where there is nowhere to ask.
func confirmations(cmd *cobra.Command, opts *options, w written) (diff.Renames, error) {
	if opts.jsonOut {
		return diff.Renames{}, nil
	}

	return ConfirmRenames(cmd.InOrStdin(), cmd.OutOrStdout(), w.live, w.desired)
}

// generate renders the operations into the configured language and writes the file they go in.
func generate(opts *options, t *target, w written, ops ir.Operations, refused []diff.Refusal,
	confirmed diff.Renames) (generated, error) {
	result := generated{
		Database:  t.name,
		Language:  t.cfg.Migrations.Language,
		Renames:   len(confirmed.Tables) + len(confirmed.Columns),
		Unmatched: unmatchedOf(w, confirmed),
		Refusals:  describedRefusals(refused),
	}

	if len(ops) == 0 {
		return result, nil
	}

	body, err := renderWith(t.cfg.Migrations.Language, w.file, ops, nil)
	if err != nil {
		return generated{}, NewExitError(ExitValidation, err)
	}

	file, err := writeGenerated(opts, t, w.file, body)
	if err != nil {
		return generated{}, err
	}

	result.File = file
	result.Operations = kindNames(ops)

	return result, nil
}

// unmatchedOf names every rename this run proposed and nothing confirmed, which is what a drop is.
func unmatchedOf(w written, confirmed diff.Renames) []string {
	var unmatched []string

	for _, one := range diff.Candidates(w.live, w.desired, confirmed) {
		unmatched = append(unmatched, one.Describe())
	}

	return unmatched
}

// describedRefusals renders every change the differ would not propose as the lines it renders to.
func describedRefusals(refused []diff.Refusal) []string {
	lines := make([]string, 0, len(refused))
	for _, one := range refused {
		lines = append(lines, one.Describe())
	}

	return lines
}

// kindNames names the operations the generated migration carries, in the order it carries them.
func kindNames(ops ir.Operations) []ir.Kind {
	kinds := make([]ir.Kind, 0, len(ops))
	for _, op := range ops {
		kinds = append(kinds, op.Kind())
	}

	return kinds
}

// A generated migration goes through migration.New, checkUnclaimed and writeNew -- the same three
// migr create uses -- so there is one file format and one writer, and a version another file already
// claims is refused here exactly as it is there.

// writeGenerated puts the generated body in the migration file this run claimed at the start.
func writeGenerated(opts *options, t *target, m migration.Migration, body string) (string, error) {
	path := filepath.Join(t.cfg.Migrations.Dir, m.Filename())
	if err := writeNew(path, body); err != nil {
		return "", err
	}

	opts.log.Info("wrote a generated migration", "file", path, "version", m.Version)

	return path, nil
}

// Both halves of the sql format's answer are in one refusal, because both are true and the second
// is the one an operator needs: that format cannot be written, and a project in it has no desired
// schema to write about either. Every statement in one is ir.Raw, whose effect nothing can read.

// unwritableLanguage says why a generated migration cannot be written in one language.
func unwritableLanguage(lang config.Language) error {
	reason := fmt.Sprintf("migrations.language: %s: nothing here writes a generated migration in "+
		"that language (expected one of: %s)", lang, joinLanguages(renderable()))

	next := "set migrations.language in migr.yaml to one of those to generate a migration in it"

	if lang != config.LanguageSQL {
		return remedy.With(errors.New(reason), next)
	}

	return remedy.With(errors.New(reason+". Nor would there be anything to write about: every "+
		"statement in a .sql migration reaches the database as a raw operation, whose effect on the "+
		"schema migr cannot read, so the schema those migrations describe cannot be read off them at "+
		"all"), "write the migration by hand: migr generates migrations in "+
		proseLanguages(renderable(), "and")+" projects only")
}

// renderWith writes the operations as the source of one language, refusing one that writes none.
func renderWith(lang config.Language, m migration.Migration, ops ir.Operations,
	replaces []string) (string, error) {
	render, known := renderers[lang]
	if !known {
		return "", unwritableLanguage(lang)
	}

	return render(m, ops, replaces)
}

// renderable names every language a generated migration can be written in, in declaration order.
func renderable() []config.Language {
	var langs []config.Language

	for _, lang := range config.Languages() {
		if _, known := renderers[lang]; known {
			langs = append(langs, lang)
		}
	}

	return langs
}

// generated is the migration this command wrote, in the form --json reports it.
type generated struct {
	// File is the path written, absent where the two schemas already agreed.
	File string `json:"file,omitempty"`
	// Database is the name migr.yaml holds the target under.
	Database string `json:"database"`
	// Against is what the migrations were compared with: the database, or the declared schema.
	Against string `json:"against"`
	// Language is what the migration was written in, spelled as migr.yaml spells it.
	Language config.Language `json:"language"`
	// Operations are the operations it carries, in the order it carries them.
	Operations []ir.Kind `json:"operations,omitempty"`
	// Renames is how many renames were confirmed, which is how many drops did not happen.
	Renames int `json:"renames"`
	// Unmatched names every likely rename nothing confirmed, each of which is a drop and a create.
	Unmatched []string `json:"unmatched,omitempty"`
	// Refusals are the changes the differ would not propose, so the migration does not close the gap.
	Refusals []string `json:"refusals,omitempty"`
}

// A command that printed only the operations would write a migration that silently does not close
// the gap, so both of the differ's return values are rendered.

// String renders what was written, what was not proposed, and what nothing confirmed.
func (g generated) String() string {
	var out strings.Builder

	writeDiffFile(&out, g)
	writeUnmatched(&out, g)
	writeRefusals(&out, g)

	return out.String()
}

// writeDiffFile names the migration that was written, or says the two schemas already agreed.
func writeDiffFile(out io.Writer, g generated) {
	if g.File == "" && g.Against == againstSchema {
		fmt.Fprintln(out, "the migrations already describe the declared schema; nothing to write")

		return
	}

	if g.File == "" {
		fmt.Fprintf(out, "%s already holds the schema the migrations describe; nothing to write\n",
			g.Database)

		return
	}

	fmt.Fprintf(out, "wrote %s\n  %d operations: %s\n", g.File, len(g.Operations),
		joinKinds(g.Operations))

	if g.Renames > 0 {
		fmt.Fprintf(out, "  %d confirmed %s, which is %d drops that did not happen\n",
			g.Renames, plural(g.Renames, "rename", "renames"), g.Renames)
	}
}

// writeUnmatched names every likely rename nothing confirmed, each of which reached the file as a drop.
func writeUnmatched(out io.Writer, g generated) {
	if len(g.Unmatched) == 0 {
		return
	}

	fmt.Fprintf(out, "\n%d likely %s nothing confirmed, so each is a drop and a create:\n",
		len(g.Unmatched), plural(len(g.Unmatched), "rename", "renames"))

	for _, one := range g.Unmatched {
		fmt.Fprintf(out, "  ~ %s\n", one)
	}
}

// writeRefusals names every change the differ would not propose, which is a gap the file leaves open.
func writeRefusals(out io.Writer, g generated) {
	if len(g.Refusals) == 0 {
		return
	}

	fmt.Fprintf(out, "\n%d %s this migration does not close, because no operation expresses it:\n",
		len(g.Refusals), plural(len(g.Refusals), "difference", "differences"))

	for _, one := range g.Refusals {
		fmt.Fprintf(out, "  × %s\n", one)
	}

	fmt.Fprint(out, "\nSo this migration does not close the gap. `schema.Unrepresentable` lists "+
		"everything\nin this database the twenty operations cannot express, which is the whole "+
		"picture\nrather than this diff's part of it.\n")
}

// joinKinds renders the operations a generated migration carries, for a line a human reads.
func joinKinds(kinds []ir.Kind) string {
	names := make([]string, 0, len(kinds))
	for _, one := range kinds {
		names = append(names, string(one))
	}

	return strings.Join(names, ", ")
}

// renderers names what writes a generated migration in each language, which is every one but sql.
var renderers = map[config.Language]func(migration.Migration, ir.Operations, []string) (string, error){
	config.LanguageGo:         golang.Render,
	config.LanguageTypeScript: typescript.Render,
	config.LanguagePython:     python.Render,
}
