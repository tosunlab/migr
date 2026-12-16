package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// accountsMigration creates the table a later migration keys a new table to.
const accountsMigration = `package migrations

import (
	"context"

	migr "github.com/tosunlab/migr/sdk/go"
)

type Migration20261001T090000 struct{}

func (Migration20261001T090000) Up(ctx context.Context, s *migr.Schema) error {
	return s.CreateTable("accounts").Column("id", migr.Int64()).PrimaryKey("id").Apply(ctx)
}

func init() { migr.Register(Migration20261001T090000{}) }
`

// ticketsMigration creates a table and keys it to one an earlier migration created.
const ticketsMigration = `package migrations

import (
	"context"

	migr "github.com/tosunlab/migr/sdk/go"
)

type Migration20261001T090100 struct{}

func (Migration20261001T090100) Up(ctx context.Context, s *migr.Schema) error {
	if err := s.CreateTable("tickets").
		Column("id", migr.Int64()).
		Column("owner", migr.Int64()).
		PrimaryKey("id").
		Apply(ctx); err != nil {
		return err
	}

	return s.Table("tickets").
		AddForeignKey("fk_tickets_owner", []string{"owner"}, "accounts", []string{"id"}).
		Apply(ctx)
}

func init() { migr.Register(Migration20261001T090100{}) }
`

// keyedProject stages a Go project against SQLite holding the two migrations above and nothing else.
func keyedProject(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	config := filepath.Join(dir, "migr.yaml")

	body := fmt.Sprintf(`version: 1
migrations:
  dir: ./migrations
  language: go
databases:
  default:
    driver: sqlite
    dsn: %s
history:
  table: migr_keyed_history
`, filepath.Join(dir, "app.db"))

	if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
		t.Fatalf("staging migr.yaml: %v", err)
	}

	writeSQLiteGoModule(t, dir)

	migrations := filepath.Join(dir, "migrations")
	if err := os.MkdirAll(migrations, 0o700); err != nil {
		t.Fatalf("staging the migrations directory: %v", err)
	}

	for name, source := range map[string]string{
		"20261001T090000_accounts.go": accountsMigration,
		"20261001T090100_tickets.go":  ticketsMigration,
	} {
		if err := os.WriteFile(filepath.Join(migrations, name), []byte(source), 0o600); err != nil {
			t.Fatalf("staging %s: %v", name, err)
		}
	}

	return config
}

func TestAKeyFromANewTableToAnExistingOnePassesRequireSafeAtWhatItCostsTheReferencedTable(t *testing.T) {
	config := keyedProject(t)

	plan := migrOut(t, config, "plan", "--safety")
	want := "add_foreign_key  emulated: table rebuild  brief_exclusive " +
		"(on a table this migration creates, locking the existing table it references)"

	if !strings.Contains(plan, want) {
		t.Errorf("migr plan --safety does not say %q:\n%s", want, plan)
	}

	for _, command := range [][]string{{"plan", "--require-safe"}, {"validate", "--require-safe"}} {
		if err := migr(t, config, command...); err != nil {
			t.Errorf("migr %v over a key from a new table to an existing one: %v", command, err)
			t.Log("The new table had no clients when the migration began; the key costs what SQLite")
			t.Log("declares it takes of the rest of the database, brief_exclusive, held to that under load.")
		}
	}
}
