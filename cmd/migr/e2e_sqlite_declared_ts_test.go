//go:build conformance

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/cli"
)

// declaredTSBase is diffBase written in TypeScript: the table every declaration here starts from.
const declaredTSBase = `import { defineMigration, literal, t } from "@migr/sdk";

export default defineMigration({
  async up(s) {
    await s
      .createTable("people")
      .column("id", t.int64())
      .column("email", t.string(255))
      .column("note", t.text())
      .null()
      .default(literal(""))
      .primaryKey("id")
      .apply();

    await s.table("people").addIndex("idx_people_email", "email").addUnique("uq_people_email", "email").apply();
  },
});
`

// declaredTS states what declaredTSBase builds, plus a column and a table with an index.
const declaredTS = `import { defineSchema, literal, t } from "@migr/sdk";

export default defineSchema(async (s) => {
  await s
    .createTable("people")
    .column("id", t.int64())
    .column("email", t.string(255))
    .column("note", t.text())
    .null()
    .default(literal(""))
    .column("nickname", t.string(64))
    .null()
    .primaryKey("id")
    .apply();

  await s.table("people").addIndex("idx_people_email", "email").addUnique("uq_people_email", "email").apply();

  await s.createTable("teams").column("id", t.int64()).column("name", t.string(64)).primaryKey("id").apply();

  await s.table("teams").addIndex("idx_teams_name", "name").apply();
});
`

// declaredTSChange is the migration that makes, by hand, the change declaredTS declares.
const declaredTSChange = `import { defineMigration, t } from "@migr/sdk";

export default defineMigration({
  async up(s) {
    await s.table("people").addColumn("nickname", t.string(64)).null().apply();

    await s.createTable("teams").column("id", t.int64()).column("name", t.string(64)).primaryKey("id").apply();

    await s.table("teams").addIndex("idx_teams_name", "name").apply();
  },
});
`

// declaredTSProject writes a TypeScript project over SQLite, with declaredTS as its declared schema.
func declaredTSProject(t *testing.T) (config, database string) {
	t.Helper()

	dir := t.TempDir()
	config = filepath.Join(dir, "migr.yaml")
	database = filepath.Join(dir, "app.db")

	write(t, config, fmt.Sprintf(`version: 1
migrations:
  dir: ./migrations
  language: typescript
databases:
  default:
    driver: sqlite
    dsn: %s
history:
  table: %s
lock:
  timeout: 5s
`, database, diffHistoryTable))

	writePackage(t, dir)

	for _, sub := range []string{"migrations", "schema"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o750); err != nil {
			t.Fatalf("staging %s: %v", sub, err)
		}
	}

	write(t, filepath.Join(dir, "migrations", "20260930T120000_add_people.ts"), declaredTSBase)
	write(t, filepath.Join(dir, "schema", "schema.ts"), declaredTS)

	return config, database
}

func TestATypeScriptDeclaredSchemaChangeWritesTheMigrationTheEquivalentLiveDiffWrites(t *testing.T) {
	config, database := declaredTSProject(t)

	_, err := migrReport(t, config, "diff", "--from-schema", "--check")
	if code := cli.ExitCode(err); code != cli.ExitDrift {
		t.Fatalf("a check against a schema declaring more exited %d: %v", code, err)
	}

	if out := migrOut(t, config, "diff", "--from-schema", "next"); !strings.Contains(out, "add_column") {
		t.Fatalf("diff --from-schema did not write the change:\n%s", out)
	}

	if _, statErr := os.Stat(database); !os.IsNotExist(statErr) {
		t.Errorf("a diff from the declared schema created %s: %v", database, statErr)
	}

	declared := generatedOnce(t, config)

	write(t, filepath.Join(filepath.Dir(config), "migrations", declaredChangeVersion+"_add_teams.ts"),
		declaredTSChange)

	if err := migr(t, config, "up"); err != nil {
		t.Fatalf("up: %v", err)
	}

	undoChange(t, database)
	migrOut(t, config, "diff", "next")

	if live := generatedOnce(t, config); live != declared {
		t.Errorf("the declared schema wrote\n%s\nand the equivalent live diff wrote\n%s", declared, live)
	}
}
