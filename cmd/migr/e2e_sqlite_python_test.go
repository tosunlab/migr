package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	stdruntime "runtime"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/driver/sqlite"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/migration"
)

// The Python stack, end to end, against a real database.
//
// M7-T7 proved the SDK emits the same IR as Go for a set of fixtures over a database that answered
// from a manifest, and internal/source/python proves what migr diff renders round-trips through the
// SDK byte for byte. Nothing below those had run a Python migration through the adapter, the driver
// and a database at once: migr up starts the interpreter the adapter found, the SQLite driver
// compiles what the migration emits, and the file holds the result.
//
// Untagged like this engine's other suites: SQLite needs only a t.TempDir(), and make test now runs
// the Python suite, so python3 and the venv module are present where this is meant to run. A machine
// without them is one that cannot run the Python half at all, so this says which half is missing and
// skips rather than fails -- the rule internal/runtime/python's own untagged tests keep, where the
// conformance tag is what turns the same absence into a failure.

// pyHistoryTable keeps this suite's runs out of every other table here.
const pyHistoryTable = "migr_e2e_sqlite_python"

// pyPeople is the migration this project's round trip is measured over, written as migr create writes one.
const pyPeople = `"""Create the people table this project's round trip is measured over."""

from migr import Column, TableDef, t


def up(s):
    (
        s.create_table("py_people")
        .column("id", t.int64())
        .column("email", t.string(255))
        .column("note", t.text()).null()
        .primary_key("id")
        .apply()
    )


def down(s):
    (
        s.table("py_people")
        .drop()
        .was(
            TableDef(
                columns=[
                    Column(name="id", type=t.int64()),
                    Column(name="email", type=t.string(255)),
                    Column(name="note", type=t.text(), nullable=True),
                ],
                primary_key=["id"],
            )
        )
        .apply()
    )
`

// pyPeopleName is what that migration is called, and the version its history is keyed by.
const pyPeopleName = "20260929T150000_add_py_people.py"

func TestMigrCreateWritesADiscoverablePythonMigration(t *testing.T) {
	config := pythonConfigOnly(t)

	out := migrOut(t, config, "create", "add_users", "--lang", "python")

	written := strings.TrimSpace(strings.TrimPrefix(out, "created "))

	parsed, err := migration.Parse(filepath.Base(written))
	if err != nil {
		t.Fatalf("create wrote %q, which discovery refuses: %v", written, err)
	}

	if parsed.Ext != ".py" {
		t.Errorf("create wrote a %q file, want a .py one", parsed.Ext)
	}

	body := read(t, written)

	for _, want := range []string{"from migr import", "def up(s):", "def down(s):"} {
		if !strings.Contains(body, want) {
			t.Errorf("the created migration carries no %q:\n%s", want, body)
		}
	}

	t.Log("create needs no interpreter: it writes a template the language owns, which is why this")
	t.Log("case takes no venv and proves only that the CLI routes --lang python to a .py file.")
}

func TestThePythonStackAppliesStatusesAndRollsBackAgainstSQLite(t *testing.T) {
	config, database := pythonProject(t)

	before := sqliteDigestOf(t, database, pyHistoryTable)

	if err := migr(t, config, "up"); err != nil {
		t.Fatalf("up: %v", err)
	}

	applied := sqliteDigestOf(t, database, pyHistoryTable)
	if applied == before {
		t.Fatal("up left the schema as it found it, so the Python migration emitted nothing")
	}

	status := migrOut(t, config, "status")
	if got := stateOf(t, status, "add_py_people"); got != "applied" {
		t.Errorf("status reports add_py_people %q, want applied:\n%s", got, status)
	}

	if err := migr(t, config, "down"); err != nil {
		t.Fatalf("down: %v", err)
	}

	if got := sqliteDigestOf(t, database, pyHistoryTable); got != before {
		t.Errorf("the authored rollback did not restore the starting schema, got:\n%s", got)
	}

	t.Log("The down is authored and drops the table, which proves the Python runtime runs both")
	t.Log("directions -- the adapter, the SQLite driver and the database, one Python migration.")
}

func TestADiffWritesAPythonMigrationThatAppliesAndDerivesItsOwnDown(t *testing.T) {
	config, database := pythonProject(t)

	if err := migr(t, config, "up"); err != nil {
		t.Fatalf("up: %v", err)
	}

	want := sqliteSnapshotOf(t, database, pyHistoryTable)

	pythonDriftDropsNote(t, database)

	if drifted := sqliteSnapshotOf(t, database, pyHistoryTable); drifted.Equal(*want) {
		t.Fatal("the drift this case applies changed nothing")
	}

	out := migrOut(t, config, "diff", "restore_note")

	generated := pythonGenerated(t, config)
	if len(generated) != 1 {
		t.Fatalf("diff wrote %v, want one migration:\n%s", generated, out)
	}

	rendered := read(t, generated[0])

	if !strings.HasSuffix(generated[0], ".py") || !strings.Contains(rendered, "add_column") {
		t.Fatalf("diff did not write a Python migration adding the column back:\n%s", rendered)
	}

	if err := migr(t, config, "validate"); err != nil {
		t.Fatalf("the migration diff wrote does not pass this project's own validate: %v\n\n%s",
			err, rendered)
	}

	if err := migr(t, config, "up"); err != nil {
		t.Fatalf("the migration diff wrote does not apply: %v\n\n%s", err, rendered)
	}

	if closed := sqliteSnapshotOf(t, database, pyHistoryTable); !closed.Equal(*want) {
		t.Errorf("the generated migration did not close the gap, got:\n%s",
			sqliteDigestOf(t, database, pyHistoryTable))
	}

	if err := migr(t, config, "down", "--step", "1"); err != nil {
		t.Fatalf("the generated migration has no derived inverse that runs: %v", err)
	}

	if rolled := sqliteSnapshotOf(t, database, pyHistoryTable); rolled.Equal(*want) {
		t.Error("rolling the generated migration back landed on the schema it was meant to reach")
	}

	t.Log("The generated migration authors no down, so migr derives one from what its up emitted --")
	t.Log("which the render writes every from payload out for, and which this rolls back to prove.")
}

// pythonProject writes a Python project over SQLite with its migration and a venv, returning both paths.
func pythonProject(t *testing.T) (config, database string) {
	t.Helper()

	dir := pythonProjectDir(t)
	config = filepath.Join(dir, "migr.yaml")
	database = filepath.Join(dir, "app.db")

	writePythonConfig(t, config, database)

	migrations := filepath.Join(dir, "migrations")
	if err := os.MkdirAll(migrations, 0o750); err != nil {
		t.Fatalf("staging the migrations directory: %v", err)
	}

	write(t, filepath.Join(migrations, pyPeopleName), pyPeople)

	return config, database
}

// pythonConfigOnly writes a Python project with a migrations directory but no venv, for migr create.
func pythonConfigOnly(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	config := filepath.Join(dir, "migr.yaml")

	writePythonConfig(t, config, filepath.Join(dir, "app.db"))

	if err := os.MkdirAll(filepath.Join(dir, "migrations"), 0o750); err != nil {
		t.Fatalf("staging the migrations directory: %v", err)
	}

	return config
}

// writePythonConfig stages a migr.yaml naming Python over SQLite, with this suite's own history table.
func writePythonConfig(t *testing.T, config, database string) {
	t.Helper()

	write(t, config, fmt.Sprintf(`version: 1
migrations:
  dir: ./migrations
  language: python
databases:
  default:
    driver: sqlite
    dsn: %s
history:
  table: %s
lock:
  timeout: 5s
validation:
  allow_destructive: [drop_column, drop_table]
`, database, pyHistoryTable))
}

// pythonProjectDir returns a project directory whose .venv can import this repository's own SDK.
func pythonProjectDir(t *testing.T) string {
	t.Helper()

	python := requirePython(t)

	dir := t.TempDir()

	venv := filepath.Join(dir, ".venv")

	create := exec.Command(python, "-m", "venv", "--without-pip", venv)
	if out, err := create.CombinedOutput(); err != nil {
		t.Skipf("this machine cannot create a venv, so the Python stack cannot run here: %v\n%s",
			err, out)
	}

	interpreter := venvInterpreter(venv)

	located, err := exec.Command(interpreter, "-c",
		"import sysconfig; print(sysconfig.get_path('purelib'))").Output()
	if err != nil {
		t.Fatalf("asking the venv where its site-packages are: %v", err)
	}

	purelib := strings.TrimSpace(string(located))

	src, err := filepath.Abs(filepath.Join("..", "..", "sdk", "python", "src"))
	if err != nil {
		t.Fatalf("resolving the SDK source: %v", err)
	}

	write(t, filepath.Join(purelib, "migr.pth"), src+"\n")

	return dir
}

// requirePython returns the python3 the suite runs, skipping out loud when there is none to run.
func requirePython(t *testing.T) string {
	t.Helper()

	python, err := exec.LookPath("python3")
	if err != nil {
		python, err = exec.LookPath("python")
	}

	if err != nil {
		t.Skipf("no python3 or python on PATH, which the Python stack needs to run: %v", err)
	}

	reported, err := exec.Command(python, "-c",
		"import sys; print('%d.%d' % sys.version_info[:2])").Output()
	if err != nil {
		t.Skipf("python3 would not report its version, so the Python stack cannot run: %v", err)
	}

	if version := strings.TrimSpace(string(reported)); !pythonAtLeast311(version) {
		t.Skipf("python3 is %s, and the SDK needs 3.11 or newer, so this skips rather than fails",
			version)
	}

	src := filepath.Join("..", "..", "sdk", "python", "src", "migr")
	if _, err := os.Stat(src); err != nil {
		t.Skipf("the python SDK source is not present to run the stack against: %v", err)
	}

	return python
}

// venvInterpreter is the interpreter a virtual environment holds, which Windows lays out differently.
func venvInterpreter(venv string) string {
	if stdruntime.GOOS == "windows" {
		return filepath.Join(venv, "Scripts", "python.exe")
	}

	return filepath.Join(venv, "bin", "python")
}

// pythonAtLeast311 reports whether a "major.minor" version is 3.11 or newer, which is the SDK's floor.
func pythonAtLeast311(version string) bool {
	var major, minor int
	if _, err := fmt.Sscanf(version, "%d.%d", &major, &minor); err != nil {
		return false
	}

	return major > 3 || (major == 3 && minor >= 11)
}

// pythonDriftDropsNote removes the note column behind migr's back, which is the gap a diff then closes.
func pythonDriftDropsNote(t *testing.T, database string) {
	t.Helper()

	d, err := sqlite.New(driver.Options{HistoryTable: pyHistoryTable})
	if err != nil {
		t.Fatalf("building the driver: %v", err)
	}

	ctx := context.WithoutCancel(t.Context())
	conn := sqliteOpened(t, database, pyHistoryTable)

	apply(ctx, t, d, conn, ir.DropColumn{Table: "py_people", Column: "note"})
}

// pythonGenerated names every migration a diff wrote into this project beyond its own fixture.
func pythonGenerated(t *testing.T, config string) []string {
	t.Helper()

	dir := filepath.Join(filepath.Dir(config), "migrations")

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("reading the migrations directory: %v", err)
	}

	var written []string

	for _, entry := range entries {
		if !strings.Contains(entry.Name(), "add_py_people") {
			written = append(written, filepath.Join(dir, entry.Name()))
		}
	}

	return written
}
