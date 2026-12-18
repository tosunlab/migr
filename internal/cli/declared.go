package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/fold"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/migration"
	"github.com/tosunlab/migr/internal/remedy"
	"github.com/tosunlab/migr/internal/runtime"
	"github.com/tosunlab/migr/internal/runtime/protocol"
	"github.com/tosunlab/migr/internal/schema"
)

// A declared schema is read the way seeds are: a runtime is started over its own directory, in the
// migrations' language, and asked schema.declare. What it emits is folded onto an empty schema, which
// is the "to" side of a diff whose "from" is every migration folded forward -- so no database is
// opened, and the same differ, rename prompt and writer as migr diff turn the gap into a migration.
// A declaration says what exists, so only the operations that add something may appear in one.

// The two things a diff compares the migrations against, which is what its reports name.
const (
	// againstDatabase is a live database, read by introspection.
	againstDatabase = "database"
	// againstSchema is the declared schema, read from schema.dir.
	againstSchema = "schema"
)

// errNoSchemaDir marks a --from-schema run over a project whose schema directory is not there.
var errNoSchemaDir = errors.New("there is no declared schema to diff against")

// errEmptySchema marks a schema directory that declares nothing.
var errEmptySchema = errors.New("the schema directory declares nothing")

// errNotDeclaring marks a declaration that changes something rather than stating what exists.
var errNotDeclaring = errors.New("a declared schema states what exists, and changes nothing")

// errSchemaUnfoldable marks a declaration whose operations do not build one schema.
var errSchemaUnfoldable = errors.New("the declared schema does not hold together")

// errMigrationInSchema marks a schema directory holding a migration, which runs from migrations.dir alone.
var errMigrationInSchema = errors.New("the schema directory holds a migration")

// errSchemaNotDescribed marks migrations that do not describe the declared schema.
var errSchemaNotDescribed = errors.New("the migrations do not describe the declared schema")

// declaringKinds are the kinds a declaration may emit: each adds something, and none changes or removes it.
var declaringKinds = []ir.Kind{ir.KindCreateTable, ir.KindAddColumn, ir.KindAddIndex, ir.KindAddUnique,
	ir.KindAddCheck, ir.KindAddForeignKey, ir.KindAddPrimaryKey, ir.KindCreateView, ir.KindCreateSequence, ir.KindCreateExtension}

// runFromSchema diffs every migration folded forward against the declared schema, opening no database.
func runFromSchema(cmd *cobra.Command, opts *options, name string, check bool) (err error) {
	t, err := resolve(opts)
	if err != nil {
		return err
	}

	if err := checkDeclarable(t); err != nil {
		return err
	}

	var file migration.Migration
	if !check {
		if file, err = claim(opts, t, name); err != nil {
			return err
		}
	}

	found, err := t.discovered(opts)
	if err != nil {
		return err
	}

	read, err := t.offlineSource(cmd.Context(), opts, found)
	if err != nil {
		return err
	}

	defer func() { err = errors.Join(err, read.stop(context.WithoutCancel(cmd.Context()))) }()

	ordered, err := overlaid(opts, found, read.declared)
	if err != nil {
		return err
	}

	described, err := projectOf(cmd.Context(), readable{source: read.source, ordered: ordered})
	if err != nil {
		return err
	}

	declared, err := t.declaredSchema(cmd.Context(), opts)
	if err != nil {
		return err
	}

	w := written{live: described, desired: declared, file: file}
	if !check {
		return writeDiff(cmd, opts, t, w, againstSchema)
	}

	return reportGap(cmd, opts, t, w, againstSchema)
}

// checkDeclarable refuses a project whose language declares no schema, or whose schema directory is not there.
func checkDeclarable(t *target) error {
	lang := t.cfg.Migrations.Language
	if !needsRuntime(lang) {
		declarable := declarableLanguages()

		return NewExitError(ExitValidation, remedy.With(fmt.Errorf("%w: migrations.language is %s, and a "+
			"schema is declared in "+proseLanguages(declarable, "or"), errNoSchemaDir, lang),
			"declare the schema in a "+proseLanguages(declarable, "or")+" project"))
	}

	dir := t.cfg.Schema.Dir
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return NewExitError(ExitValidation, remedy.With(fmt.Errorf("%w: schema.dir %s is not a directory",
			errNoSchemaDir, dir), "declare the schema in that directory, or point schema.dir in migr.yaml at "+
			"the one that holds it"))
	}

	return nil
}

// declaredSchema starts the migrations' runtime over the schema directory and folds what it declares onto nothing.
func (t *target) declaredSchema(ctx context.Context, opts *options) (snapshot schema.Snapshot, err error) {
	dir, lang := t.cfg.Schema.Dir, t.cfg.Migrations.Language

	conn, err := driver.Offline(t.driverName(ctx, opts))
	if err != nil {
		return schema.Snapshot{}, err
	}

	adapter, err := runnable(lang, opts.runtimes)
	if err != nil {
		return schema.Snapshot{}, NewExitError(ExitValidation, err)
	}

	started, stop, err := t.at(dir).start(ctx, opts, conn, lang, adapter)
	if err != nil {
		return schema.Snapshot{}, err
	}

	defer func() { err = errors.Join(err, stop(context.WithoutCancel(ctx))) }()

	if err := checkOnlyDeclares(ctx, started, dir); err != nil {
		return schema.Snapshot{}, err
	}

	ops, err := started.Declare(ctx)
	if err != nil {
		return schema.Snapshot{}, declareFailure(err)
	}

	return foldDeclared(dir, ops)
}

// checkOnlyDeclares refuses a schema directory a runtime loaded a migration from, naming each one.
func checkOnlyDeclares(ctx context.Context, started *runtime.Session, dir string) error {
	loaded, _, err := started.Loaded(ctx)
	if err != nil {
		return err
	}

	if len(loaded) == 0 {
		return nil
	}

	names := make([]string, 0, len(loaded))
	for _, m := range loaded {
		names = append(names, m.Filename())
	}

	return NewExitError(ExitValidation, remedy.With(fmt.Errorf("%w: %s holds %s", errMigrationInSchema, dir,
		strings.Join(names, ", ")), "move each into migrations.dir: schema.dir holds the declared schema alone"))
}

// declareFailure says what to do about a runtime that could not declare, naming an SDK too old to know how.
func declareFailure(err error) error {
	var rpc *protocol.Error
	if errors.As(err, &rpc) && rpc.Code == protocol.CodeMethodNotFound {
		return NewExitError(ExitValidation, remedy.With(fmt.Errorf("asking the declared schema: %w", err),
			"upgrade the migr SDK the project uses: this one predates declared schemas"))
	}

	return fmt.Errorf("asking the declared schema: %w", err)
}

// foldDeclared refuses a declaration that changes anything or does not hold together, and returns the schema it states.
func foldDeclared(dir string, ops ir.Operations) (schema.Snapshot, error) {
	if len(ops) == 0 {
		return schema.Snapshot{}, NewExitError(ExitValidation, remedy.With(fmt.Errorf("%w: %s", errEmptySchema,
			dir), "declare the schema there; a diff against nothing would propose dropping every table"))
	}

	for i, op := range ops {
		if !slices.Contains(declaringKinds, op.Kind()) {
			return schema.Snapshot{}, NewExitError(ExitValidation, remedy.With(fmt.Errorf("%w: operation %d "+
				"is %s", errNotDeclaring, i+1, op.Kind()), "declare tables, columns, indexes, constraints, "+
				"views, sequences and extensions as they are to be; migr diff --from-schema writes the change"))
		}
	}

	declared, refused := fold.Forward(schema.Snapshot{}, ops)
	if len(refused) > 0 {
		lines := make([]string, 0, len(refused))
		for _, one := range refused {
			lines = append(lines, one.Describe())
		}

		return schema.Snapshot{}, NewExitError(ExitValidation, remedy.With(fmt.Errorf("%w:\n  %s",
			errSchemaUnfoldable, strings.Join(lines, "\n  ")), "declare each table before what refers to it"))
	}

	return declared, nil
}
