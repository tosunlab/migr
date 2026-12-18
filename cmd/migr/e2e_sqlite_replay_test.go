package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/cli"
)

// replayCreatesTeams creates the table every replay project starts from.
const replayCreatesTeams = "-- migr:up\nCREATE TABLE e2e_teams (id integer PRIMARY KEY);\n\n" +
	"-- migr:down\nDROP TABLE e2e_teams;\n"

// replayProject stages a SQL project against SQLite holding the teams table and one migration after it.
func replayProject(t *testing.T, second string) (config, dir string) {
	t.Helper()

	dir = t.TempDir()
	config = filepath.Join(dir, "migr.yaml")

	body := fmt.Sprintf(`version: 1
migrations:
  dir: ./migrations
  language: sql
databases:
  default:
    driver: sqlite
    dsn: %s
validation:
  allow_destructive: [raw]
`, filepath.Join(dir, "app.db"))

	if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
		t.Fatalf("staging migr.yaml: %v", err)
	}

	migrations := filepath.Join(dir, "migrations")
	if err := os.MkdirAll(migrations, 0o750); err != nil {
		t.Fatalf("staging the migrations directory: %v", err)
	}

	for name, body := range map[string]string{
		"20261101T090000_add_e2e_teams.sql": replayCreatesTeams,
		"20261101T090100_add_e2e_motto.sql": second,
	} {
		if err := os.WriteFile(filepath.Join(migrations, name), []byte(body), 0o600); err != nil {
			t.Fatalf("staging %s: %v", name, err)
		}
	}

	return config, dir
}

func TestADownThatLeavesWhatItsUpAddedFailsTheReplayNamingItAndWhatItLeft(t *testing.T) {
	config, dir := replayProject(t, "-- migr:up\nALTER TABLE e2e_teams ADD COLUMN motto text;\n\n"+
		"-- migr:down\nSELECT 1;\n")
	scratch := t.TempDir()
	t.Setenv("TMPDIR", scratch)

	out, err := migrReport(t, config, "validate", "--dev-url", "temp")
	if code := cli.ExitCode(err); code != cli.ExitValidation {
		t.Fatalf("validate exited %d: %v\n%s", code, err, out)
	}

	for _, want := range []string{"20261101T090100_add_e2e_motto.sql", "replay",
		"rolling it back did not return the schema to what it was before it ran", "motto",
		"a migration's down must return the schema to exactly what its up found",
		"2 migrations applied and 0 rolled back"} {
		if !strings.Contains(out, want) {
			t.Errorf("the report does not say %q:\n%s", want, out)
		}
	}

	if _, err := os.Stat(filepath.Join(dir, "app.db")); !os.IsNotExist(err) {
		t.Errorf("replaying touched the database migr.yaml names: %v", err)
	}

	if left, err := os.ReadDir(scratch); err != nil || len(left) > 0 {
		t.Errorf("the temporary database outlived its replay: %v %v", left, err)
	}
}

func TestADownThatFailsFailsTheReplayWithTheDatabasesOwnError(t *testing.T) {
	config, _ := replayProject(t, "-- migr:up\nALTER TABLE e2e_teams ADD COLUMN motto text;\n\n"+
		"-- migr:down\nALTER TABLE e2e_nothing DROP COLUMN motto;\n")

	out, err := migrReport(t, config, "validate", "--dev-url", "temp")
	if code := cli.ExitCode(err); code != cli.ExitValidation {
		t.Fatalf("validate exited %d: %v\n%s", code, err, out)
	}

	for _, want := range []string{"20261101T090100_add_e2e_motto.sql", "rolling it back failed", "e2e_nothing",
		"not rolled back: the replay stopped at 20261101T090100_add_e2e_motto.sql",
		"20261101T090000_add_e2e_teams.sql down"} {
		if !strings.Contains(out, want) {
			t.Errorf("the report does not say %q:\n%s", want, out)
		}
	}
}

func TestASoundProjectReplaysIntoTheSameDevDatabaseAgainAndAgain(t *testing.T) {
	config, dir := replayProject(t, "-- migr:up\nALTER TABLE e2e_teams ADD COLUMN motto text;\n\n"+
		"-- migr:down\nALTER TABLE e2e_teams DROP COLUMN motto;\n")
	dev := filepath.Join(dir, "dev.db")

	for range 2 {
		out, err := migrReport(t, config, "validate", "--dev-url", dev)
		if err != nil {
			t.Fatalf("validate: %v\n%s", err, out)
		}

		if !strings.Contains(out, "Replayed into "+dev) || !strings.Contains(out, "2 migrations applied and 2 rolled back") {
			t.Errorf("the report does not say what the replay did:\n%s", out)
		}
	}

	if _, err := os.Stat(dev); err != nil {
		t.Errorf("the replay never reached the --dev-url database: %v", err)
	}

	if _, err := os.Stat(filepath.Join(dir, "app.db")); !os.IsNotExist(err) {
		t.Errorf("replaying touched the database migr.yaml names: %v", err)
	}
}

func TestAnUpThatFailsLeavesTheDevDatabaseReadyForTheNextReplay(t *testing.T) {
	config, dir := replayProject(t, "-- migr:up\nALTER TABLE e2e_teams ADD COLUMN motto text;\n"+
		"ALTER TABLE e2e_nothing ADD COLUMN motto text;\n\n-- migr:down\nALTER TABLE e2e_teams DROP COLUMN motto;\n")
	dev := filepath.Join(dir, "dev.db")

	for range 2 {
		out, err := migrReport(t, config, "validate", "--dev-url", dev)
		if code := cli.ExitCode(err); code != cli.ExitValidation {
			t.Fatalf("validate exited %d: %v\n%s", code, err, out)
		}

		for _, want := range []string{"applying it failed", "e2e_nothing", "1 migration applied and 1 rolled back"} {
			if !strings.Contains(out, want) {
				t.Errorf("the report does not say %q:\n%s", want, out)
			}
		}
	}
}

func TestADownThatFailsPartWayIsAProblemNotAQuietStop(t *testing.T) {
	config, _ := replayProject(t, "-- migr:up\nALTER TABLE e2e_teams ADD COLUMN motto text;\n\n"+
		"-- migr:down\n-- migr:no-transaction\nALTER TABLE e2e_teams DROP COLUMN motto;\n"+
		"ALTER TABLE e2e_nothing DROP COLUMN extra;\n")

	out, err := migrReport(t, config, "validate", "--dev-url", "temp")
	if code := cli.ExitCode(err); code != cli.ExitValidation {
		t.Fatalf("a rollback that failed part way exited %d: %v\n%s", code, err, out)
	}

	for _, want := range []string{"rolling it back failed", "e2e_nothing", "statements 1 through 1 stayed applied"} {
		if !strings.Contains(out, want) {
			t.Errorf("the report does not say %q:\n%s", want, out)
		}
	}
}

func TestAnUpLeftBetweenStatesNamesItselfAsWhereTheReplayStopped(t *testing.T) {
	config, _ := replayProject(t, "-- migr:up\n-- migr:no-transaction\nALTER TABLE e2e_teams ADD COLUMN motto text;\n"+
		"ALTER TABLE e2e_nothing ADD COLUMN extra text;\n\n-- migr:down\nALTER TABLE e2e_teams DROP COLUMN motto;\n")

	out, err := migrReport(t, config, "validate", "--dev-url", "temp")
	if code := cli.ExitCode(err); code != cli.ExitValidation {
		t.Fatalf("validate exited %d: %v\n%s", code, err, out)
	}

	if want := "20261101T090000_add_e2e_teams.sql down: not rolled back: 20261101T090100_add_e2e_motto.sql " +
		"was left between states"; !strings.Contains(out, want) {
		t.Errorf("the report does not say %q:\n%s", want, out)
	}
}

func TestADeclaredIrreversibleMigrationStopsTheReplayWithoutFailingIt(t *testing.T) {
	config, dir := replayProject(t, "-- migr:up\nALTER TABLE e2e_teams ADD COLUMN motto text;\n\n"+
		"-- migr:irreversible: the motto cannot be recovered\n")

	out, err := migrReport(t, config, "validate", "--dev-url", filepath.Join(dir, "dev.db"))
	if err != nil {
		t.Fatalf("validate: %v\n%s", err, out)
	}

	for _, want := range []string{"2 migrations applied and 0 rolled back",
		"20261101T090100_add_e2e_motto.sql down: not rolled back: 20261101T090100_add_e2e_motto.sql declares " +
			"that it cannot be undone",
		"20261101T090000_add_e2e_teams.sql down: not rolled back",
		"The database keeps what the replay did not roll back"} {
		if !strings.Contains(out, want) {
			t.Errorf("the report does not say %q:\n%s", want, out)
		}
	}
}

func TestADevDatabaseHoldingAnythingIsRefusedBeforeAnythingRuns(t *testing.T) {
	config, dir := replayProject(t, "-- migr:up\nALTER TABLE e2e_teams ADD COLUMN motto text;\n\n"+
		"-- migr:down\nALTER TABLE e2e_teams DROP COLUMN motto;\n")

	if err := migr(t, config, "up"); err != nil {
		t.Fatalf("up: %v", err)
	}

	stderr := migrFailure(t, config, "validate", "--dev-url", filepath.Join(dir, "app.db"))

	for _, want := range []string{"the --dev-url database is not empty", "e2e_teams",
		"point --dev-url at an empty database nothing else uses"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("the refusal does not say %q:\n%s", want, stderr)
		}
	}

	if out := migrOut(t, config, "status"); !strings.Contains(out, "2 applied") {
		t.Errorf("a refused replay changed the database it was pointed at:\n%s", out)
	}
}
