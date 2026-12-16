package cli

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/driver"
)

// Under the declares acts the scripted runtime migrates as actTypes does -- one table, scripted -- and
// answers schema.declare with that table and more, a drop, or nothing; actTypes declares the table
// exactly, so its migrations already describe what it declares.

// declaringProject stages a Go project of one migration, a second past noon, and a schema directory beside it.
func declaringProject(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := undeclaredProject(t)
	if err := os.MkdirAll(filepath.Join(dir, "schema"), 0o750); err != nil {
		t.Fatalf("staging the schema directory: %v", err)
	}

	return dir, f, drivers
}

// undeclaredProject stages that project with no schema directory at all.
func undeclaredProject(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := goProject(t)
	write(t, filepath.Join(dir, scaffoldDir, versionAt(1)+"_first.go"), "package migrations\n")

	return dir, f, drivers
}

// misplacedProject stages a schema directory holding a migration, which belongs in migrations.dir.
func misplacedProject(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := declaringProject(t)
	write(t, filepath.Join(dir, "schema", versionAt(5)+"_stray.go"), "package schema\n")

	return dir, f, drivers
}

func TestADiffFromTheDeclaredSchemaWritesTheMigrationThatTakesTheMigrationsThereOpeningNoDatabase(t *testing.T) {
	dir, f, drivers := declaringProject(t)

	stdout, _, err := runDiffing(t, dir, actDeclaresMore, drivers, "diff", "--from-schema")
	if err != nil {
		t.Fatalf("diff --from-schema: %v", err)
	}

	if written := generatedFiles(t, dir); len(written) != 1 || !strings.Contains(stdout, "add_index") {
		t.Fatalf("it wrote %v and reported:\n%s\nwant one migration adding the declared index", written, stdout)
	}

	if slices.Contains(f.calls, "open") {
		t.Errorf("a diff from the declared schema opened the database: %v", f.calls)
	}
}

func TestADiffFromASchemaTheMigrationsAlreadyDescribeWritesNothing(t *testing.T) {
	dir, _, drivers := declaringProject(t)

	stdout, _, err := runDiffing(t, dir, actTypes, drivers, "diff", "--from-schema")
	if err != nil || !strings.Contains(stdout, "the migrations already describe the declared schema") {
		t.Fatalf("diff --from-schema returned %v:\n%s", err, stdout)
	}

	if written := generatedFiles(t, dir); len(written) != 0 {
		t.Errorf("it wrote %v", written)
	}
}

func TestACheckFromTheDeclaredSchemaExitsFourUntilTheMigrationsDescribeIt(t *testing.T) {
	dir, _, drivers := declaringProject(t)

	stdout, _, err := runDiffing(t, dir, actDeclaresMore, drivers, "diff", "--from-schema", "--check")
	if ExitCode(err) != ExitDrift || !strings.Contains(stdout, "add_index  idx_scripted_note") {
		t.Fatalf("a check against a schema declaring more exited %d: %v\n%s", ExitCode(err), err, stdout)
	}

	if _, _, err := runDiffing(t, dir, actTypes, drivers, "diff", "--from-schema", "--check"); err != nil {
		t.Errorf("a check against a schema the migrations describe returned %v", err)
	}

	if written := generatedFiles(t, dir); len(written) != 0 {
		t.Errorf("a check wrote %v", written)
	}
}

func TestADeclaredSchemaThatCannotBeDiffedAgainstIsRefusedSayingWhy(t *testing.T) {
	cases := map[string]struct {
		stage func(*testing.T) (string, *fake, *driver.Registry)
		act   string
		want  error
	}{
		"a declaration that drops something": {declaringProject, actDeclaresChange, errNotDeclaring},
		"a declaration of nothing":           {declaringProject, actDeclaresNothing, errEmptySchema},
		"no schema directory":                {undeclaredProject, actTypes, errNoSchemaDir},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			dir, _, drivers := c.stage(t)

			_, _, err := runDiffing(t, dir, c.act, drivers, "diff", "--from-schema")
			if !errors.Is(err, c.want) || ExitCode(err) != ExitValidation {
				t.Errorf("diff --from-schema returned %v (exit %d), want %v (exit %d)", err, ExitCode(err), c.want,
					ExitValidation)
			}

			if written := generatedFiles(t, dir); len(written) != 0 {
				t.Errorf("a refused diff wrote %v", written)
			}
		})
	}
}

func TestAnSDKThatPredatesDeclaredSchemasIsNamedAsTheThingToUpgrade(t *testing.T) {
	dir, _, drivers := declaringProject(t)

	_, _, err := runDiffing(t, dir, actPredatesSchemas, drivers, "diff", "--from-schema")
	if ExitCode(err) != ExitValidation || !strings.Contains(err.Error(), "schema.declare") {
		t.Fatalf("diff --from-schema over an older SDK returned %v (exit %d)", err, ExitCode(err))
	}
}
