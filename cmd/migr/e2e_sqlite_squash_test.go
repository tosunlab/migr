package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/cli"
)

// squashMotto is a third migration, so a squash of the first two leaves one after it.
const squashMotto = diffPreamble + `
func init() { migr.Register(AddMotto{}) }

// AddMotto gives teams a column, after the two migrations a squash folds in.
type AddMotto struct{}

// Up adds the column.
func (m AddMotto) Up(ctx context.Context, s *migr.Schema) error {
	return s.Table("teams").AddColumn("motto", migr.Text()).Null().Apply(ctx)
}
`

// The three versions, an hour apart so a squash of the first two has the second after the second.
const (
	squashTeamsVersion = "20260930T130000"
	squashMottoVersion = "20260930T140000"
)

// sibling writes a config for the same project over a database of its own, named after what it stands for.
func sibling(t *testing.T, config, database, name string) (string, string) {
	t.Helper()

	body, err := os.ReadFile(config)
	if err != nil {
		t.Fatalf("reading migr.yaml: %v", err)
	}

	other := filepath.Join(filepath.Dir(config), name+".db")
	path := filepath.Join(filepath.Dir(config), name+".yaml")
	write(t, path, strings.Replace(string(body), "dsn: "+database, "dsn: "+other, 1))

	return path, other
}

func TestASquashReconcilesEveryDatabaseAndASecondSquashFoldsInTheFirst(t *testing.T) {
	config, database := diffProject(t)
	migrations := filepath.Join(filepath.Dir(config), "migrations")
	write(t, filepath.Join(migrations, squashTeamsVersion+"_add_teams.go"), diffSecond)
	write(t, filepath.Join(migrations, squashMottoVersion+"_add_motto.go"), squashMotto)

	fresh, freshDatabase := sibling(t, config, database, "fresh")
	partial, _ := sibling(t, config, database, "partial")

	if err := migr(t, config, "up"); err != nil {
		t.Fatalf("up: %v", err)
	}

	if err := migr(t, partial, "up", "--to", "20260930T120000"); err != nil {
		t.Fatalf("up --to the first migration: %v", err)
	}

	if out := migrOut(t, config, "squash", "--to", squashTeamsVersion); !strings.Contains(out,
		"replaces 2 migrations, now deleted") {
		t.Fatalf("squash did not report folding in two migrations:\n%s", out)
	}

	if out := migrOut(t, config, "status"); !strings.Contains(out, "a squash: the database ran the 2") ||
		strings.Contains(out, "missing") {
		t.Errorf("status over the database that ran both does not show the squash applied:\n%s", out)
	}

	if err := migr(t, config, "up"); err != nil {
		t.Fatalf("up after the squash: %v", err)
	}

	if out, err := migrReport(t, config, "diff", "--check"); err != nil {
		t.Errorf("a drift check after the squash ended %v:\n%s", err, out)
	}

	if err := migr(t, fresh, "up"); err != nil {
		t.Fatalf("up on a fresh database: %v", err)
	}

	if adopted, rebuilt := introspected(t, database), introspected(t, freshDatabase); !rebuilt.Equal(adopted) {
		t.Errorf("a fresh database built\n%+v\nwhere the one that ran the originals holds\n%+v", rebuilt, adopted)
	}

	out, err := migrReport(t, partial, "up")
	if code := cli.ExitCode(err); code != cli.ExitRuntime || !strings.Contains(err.Error(), "ran only some") {
		t.Errorf("up over a database that ran only the first exited %d: %v\n%s", code, err, out)
		t.Log("Running the squash there would create people a second time.")
	}

	if out := migrOut(t, config, "squash", "--to", squashMottoVersion); !strings.Contains(out,
		"replaces 2 migrations, now deleted") {
		t.Fatalf("a second squash, of the first and the migration after it, reported:\n%s", out)
	}

	for _, each := range []string{config, fresh} {
		if err := migr(t, each, "up"); err != nil {
			t.Errorf("up after the second squash, under %s: %v", filepath.Base(each), err)
		}

		if out := migrOut(t, each, "status"); strings.Contains(out, "missing") || strings.Contains(out, "partial") ||
			strings.Contains(out, "pending") {
			t.Errorf("status under %s after the second squash:\n%s", filepath.Base(each), out)
			t.Log("The first squash has its own row on both -- one ran it, the other recorded it -- so")
			t.Log("the second finds every member carried however each database got there.")
		}
	}
}
