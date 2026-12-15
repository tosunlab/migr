package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// dialectHistoryTable keeps the dialect cases' runs apart from every other suite's.
const dialectHistoryTable = "migr_e2e_dialect"

// dialectMigration is the one migration every dialect case stages, its body written in its engine's dialect.
const dialectMigration = "20261216T090000_split_in_dialect.sql"

// dialectCase is one engine's .sql migration written in its own dialect, and how many statements its up holds.
type dialectCase struct {
	driver, dsn, up, down string
	statements            int
}

// planned is what migr plan --json says of each migration: the operations it compiled to.
type planned struct {
	Migrations []struct {
		Operations []struct {
			Kind string `json:"kind"`
		} `json:"operations"`
	} `json:"migrations"`
}

// checkDialect plans, applies and rolls back a case, holding the plan to the statements its up holds.
func checkDialect(t *testing.T, c dialectCase) {
	t.Helper()

	dir := t.TempDir()
	config := filepath.Join(dir, "migr.yaml")

	body := fmt.Sprintf(`version: 1
migrations:
  dir: ./migrations
  language: sql
databases:
  default:
    driver: %s
    dsn: %s
history:
  table: %s
validation:
  allow_destructive: [raw]
`, c.driver, c.dsn, dialectHistoryTable)

	migration := "-- migr:up\n" + c.up + "\n\n-- migr:down\n" + c.down + "\n"

	if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
		t.Fatalf("staging migr.yaml: %v", err)
	}

	if err := os.MkdirAll(filepath.Join(dir, "migrations"), 0o750); err != nil {
		t.Fatalf("staging the migrations directory: %v", err)
	}

	if err := os.WriteFile(filepath.Join(dir, "migrations", dialectMigration), []byte(migration), 0o600); err != nil {
		t.Fatalf("staging the migration: %v", err)
	}

	var plan planned
	if err := json.Unmarshal([]byte(migrOut(t, config, "plan", "--json")), &plan); err != nil {
		t.Fatalf("reading migr plan --json: %v", err)
	}

	if len(plan.Migrations) != 1 || len(plan.Migrations[0].Operations) != c.statements {
		t.Fatalf("migr plan split the migration into %+v, want %d statements", plan.Migrations, c.statements)
	}

	if err := migr(t, config, "up"); err != nil {
		t.Fatalf("migr up over SQL in the %s dialect: %v", c.driver, err)
	}

	if err := migr(t, config, "down"); err != nil {
		t.Fatalf("migr down over SQL in the %s dialect: %v", c.driver, err)
	}
}

func TestSQLiteSQLSplitsOnlyWhereItsOwnQuotingEnds(t *testing.T) {
	checkDialect(t, dialectCase{
		driver: "sqlite",
		dsn:    filepath.Join(t.TempDir(), "app.db"),
		up: "CREATE TABLE `e2e;dialect` (id integer PRIMARY KEY, note text);\n" +
			"INSERT INTO `e2e;dialect` VALUES (1, 'C:\\');",
		down:       "DROP TABLE `e2e;dialect`;",
		statements: 2,
	})
}
