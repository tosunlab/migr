package main

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/cli"
	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/driver/sqlite"
	"github.com/tosunlab/migr/internal/ir"
)

// declaredGo is a schema package stating what diffBase builds, plus a column and a table with an index.
const declaredGo = `package schema

import (
	"context"

	migr "github.com/tosunlab/migr/sdk/go"
)

func init() { migr.DeclareSchema(declare) }

func declare(ctx context.Context, s *migr.Schema) error {
	if err := s.CreateTable("people").
		Column("id", migr.Int64()).
		Column("email", migr.String(255)).
		Column("note", migr.Text()).Null().Default(migr.Literal("")).
		Column("nickname", migr.String(64)).Null().
		PrimaryKey("id").
		Apply(ctx); err != nil {
		return err
	}

	if err := s.Table("people").
		AddIndex("idx_people_email", "email").
		AddUnique("uq_people_email", "email").
		Apply(ctx); err != nil {
		return err
	}

	if err := s.CreateTable("teams").
		Column("id", migr.Int64()).
		Column("name", migr.String(64)).
		PrimaryKey("id").
		Apply(ctx); err != nil {
		return err
	}

	return s.Table("teams").AddIndex("idx_teams_name", "name").Apply(ctx)
}
`

// declaredChangeGo is the migration that makes, by hand, the change declaredGo declares.
const declaredChangeGo = diffPreamble + `
func init() { migr.Register(AddTeams{}) }

// AddTeams makes the change the declared schema states.
type AddTeams struct{}

// Up adds the column, the table and its index.
func (m AddTeams) Up(ctx context.Context, s *migr.Schema) error {
	if err := s.Table("people").AddColumn("nickname", migr.String(64)).Null().Apply(ctx); err != nil {
		return err
	}

	if err := s.CreateTable("teams").
		Column("id", migr.Int64()).
		Column("name", migr.String(64)).
		PrimaryKey("id").
		Apply(ctx); err != nil {
		return err
	}

	return s.Table("teams").AddIndex("idx_teams_name", "name").Apply(ctx)
}
`

// declaredChangeVersion is when that migration was written, after diffBase.
const declaredChangeVersion = "20260930T130000"

// versions finds every migration version a generated file names, which is all two equivalent files differ in.
var versions = regexp.MustCompile(`\d{8}T\d{6}`)

// declaredProject writes diffProject's Go project with declaredGo as its declared schema.
func declaredProject(t *testing.T) (config, database string) {
	t.Helper()

	config, database = diffProject(t)

	dir := filepath.Join(filepath.Dir(config), "schema")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("staging the schema directory: %v", err)
	}

	write(t, filepath.Join(dir, "schema.go"), declaredGo)

	return config, database
}

// generatedOnce reads the one migration a diff wrote, with its version blanked, and deletes it.
func generatedOnce(t *testing.T, config string) string {
	t.Helper()

	generated := diffGenerated(t, config)
	if len(generated) != 1 {
		t.Fatalf("the diff wrote %v, want one migration", generated)
	}

	path := generated[0]
	body := read(t, path)

	if err := os.Remove(path); err != nil {
		t.Fatalf("removing %s: %v", path, err)
	}

	return versions.ReplaceAllString(body, "VERSION")
}

// undoChange takes the database back to what diffBase built, behind migr's back, through the driver's compiler.
func undoChange(t *testing.T, database string) {
	t.Helper()

	d, err := sqlite.New(driver.Options{HistoryTable: diffHistoryTable})
	if err != nil {
		t.Fatalf("building the driver: %v", err)
	}

	conn := sqliteOpened(t, database, diffHistoryTable)
	for _, op := range []ir.Operation{
		ir.DropIndex{Table: "teams", Name: "idx_teams_name"},
		ir.DropTable{Table: "teams"},
		ir.DropColumn{Table: "people", Column: "nickname"},
	} {
		apply(context.WithoutCancel(t.Context()), t, d, conn, op)
	}
}

func TestADeclaredSchemaChangeWritesTheMigrationTheEquivalentLiveDiffWrites(t *testing.T) {
	config, database := declaredProject(t)

	_, err := migrReport(t, config, "diff", "--from-schema", "--check")
	if code := cli.ExitCode(err); code != cli.ExitDrift {
		t.Fatalf("a check against a schema declaring more exited %d: %v", code, err)
	}

	if out := migrOut(t, config, "diff", "--from-schema", "next"); !strings.Contains(out, "add_column") {
		t.Fatalf("diff --from-schema did not write the change:\n%s", out)
	}

	if _, statErr := os.Stat(database); !os.IsNotExist(statErr) {
		t.Errorf("a diff from the declared schema created %s: %v", database, statErr)
		t.Log("It compares the migrations with the declaration; a database is no part of that.")
	}

	if out, err := migrReport(t, config, "diff", "--from-schema", "--check"); err != nil {
		t.Errorf("a check once the generated migration is there ended %v:\n%s", err, out)
	}

	declared := generatedOnce(t, config)

	write(t, filepath.Join(filepath.Dir(config), "migrations", declaredChangeVersion+"_add_teams.go"),
		declaredChangeGo)

	if err := migr(t, config, "up"); err != nil {
		t.Fatalf("up: %v", err)
	}

	undoChange(t, database)
	migrOut(t, config, "diff", "next")

	if live := generatedOnce(t, config); live != declared {
		t.Errorf("the declared schema wrote\n%s\nand the equivalent live diff wrote\n%s", declared, live)
		t.Log("Both close the gap from what diffBase builds to what the declaration states; one reads")
		t.Log("the first from a database and the second from migrations, and neither may notice.")
	}
}
