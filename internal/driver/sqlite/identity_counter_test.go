package sqlite

import (
	"errors"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/ir"
)

// insertRows inserts n rows that let the identity counter assign their ids, one at a time.
func insertRows(t *testing.T, c *sqliteConn, table string, n int) {
	t.Helper()

	for range n {
		exec(t, c, `INSERT INTO "`+table+`" ("title") VALUES ('row')`)
	}
}

// nextID returns the id the engine assigned the row with this title, read back as text.
func nextID(t *testing.T, c *sqliteConn, table, title string) string {
	t.Helper()

	return value(t, read(t, c, `SELECT "id" FROM "`+table+`" WHERE "title" = '`+title+`'`))
}

func TestARebuildCarriesTheAutoincrementCounter(t *testing.T) {
	c := openFile(t)

	apply(t, c, identityKey(t, ir.IdentityByDefault))
	insertRows(t, c, "tickets", 10)
	exec(t, c, `DELETE FROM "tickets" WHERE "id" >= 6`)

	expanded(t, c, ir.AlterColumn{Table: "tickets", Column: "title",
		Type: pointer(mustType(t, "string(128)"))})

	exec(t, c, `INSERT INTO "tickets" ("title") VALUES ('after')`)

	if got := nextID(t, c, "tickets", "after"); got != "11" {
		t.Errorf("the row inserted after the rebuild got id %s, want 11: the rebuild reused an id", got)
	}

	t.Log("AUTOINCREMENT promises no id is reused even after the top rows go. The copy a rebuild")
	t.Log("makes would lower sqlite_sequence to the surviving maximum, so the counter is carried")
	t.Log("across the rebuild -- without that, this row would be id 6.")
}

func TestAPlainRenameKeepsTheAutoincrementCounter(t *testing.T) {
	c := openFile(t)

	apply(t, c, identityKey(t, ir.IdentityByDefault))
	insertRows(t, c, "tickets", 10)
	exec(t, c, `DELETE FROM "tickets" WHERE "id" >= 6`)

	apply(t, c, ir.RenameTable{From: "tickets", To: "issues"})

	exec(t, c, `INSERT INTO "issues" ("title") VALUES ('after')`)

	if got := nextID(t, c, "issues", "after"); got != "11" {
		t.Errorf("after a rename the next id was %s, want 11", got)
	}

	t.Log("A rename is not a rebuild: SQLite moves the sqlite_sequence row to the new name, so the")
	t.Log("counter needs nothing carried -- the control that shows the rebuild test earns its fix.")
}

func TestAnExplicitIdDataCopyAdvancesTheCounter(t *testing.T) {
	c := openFile(t)

	apply(t, c, identityKey(t, ir.IdentityByDefault))
	apply(t, c, ir.CreateTable{Table: "archive", Columns: []ir.Column{
		{Name: "id", Type: mustType(t, "int64"), Identity: ir.IdentityByDefault},
		{Name: "title", Type: mustType(t, "string(255)")},
	}, PrimaryKey: []string{"id"}})

	insertRows(t, c, "tickets", 5)

	apply(t, c, ir.DataCopy{From: "tickets", To: "archive", Columns: []ir.CopyColumn{
		{From: "id", To: "id"}, {From: "title", To: "title"},
	}})

	if got := value(t, read(t,
		c, `SELECT "seq" FROM "sqlite_sequence" WHERE "name" = 'archive'`)); got != "5" {
		t.Errorf("after copying rows with explicit ids 1..5, sqlite_sequence for the target is %s, want 5", got)
	}

	exec(t, c, `INSERT INTO "archive" ("title") VALUES ('after')`)

	if got := nextID(t, c, "archive", "after"); got != "6" {
		t.Errorf("after copying rows with explicit ids 1..5, the next id was %s, want 6", got)
	}

	t.Log("A data_copy writes each id explicitly, which AUTOINCREMENT records as the high-water")
	t.Log("mark: the next row the engine numbers for itself comes after every copied one.")
}

func TestDroppingTheKeyOfAnInlineIdentityIsRefused(t *testing.T) {
	c := openFile(t)

	apply(t, c, identityKey(t, ir.IdentityByDefault))

	_, err := c.Expand(t.Context(), ir.DropPrimaryKey{Table: "tickets"})
	if err == nil {
		t.Fatal("dropping the primary key of an identity column was not refused")
	}

	var rebuild *RebuildError
	if !errors.As(err, &rebuild) {
		t.Fatalf("the refusal is %T, want a RebuildError: %v", err, err)
	}

	if !strings.Contains(err.Error(), "identity") {
		t.Errorf("the refusal does not name the identity, so an operator cannot act on it: %v", err)
	}

	t.Log("AUTOINCREMENT exists only while the column is INTEGER PRIMARY KEY, so dropping the key")
	t.Log("would drop the counter. There is no rewrite that keeps both, so the honest answer is no.")
}

func TestAlteringAnIdentityTableKeepsTheRowidAliasAndTheCounter(t *testing.T) {
	for name, op := range map[string]ir.Operation{
		"retype the other column": ir.AlterColumn{Table: "tickets", Column: "title",
			Type: pointer(mustType(t, "string(128)"))},
		"retype the identity column": ir.AlterColumn{Table: "tickets", Column: "id",
			Type: pointer(mustType(t, "int64"))},
	} {
		t.Run(name, func(t *testing.T) {
			c := openFile(t)

			apply(t, c, identityKey(t, ir.IdentityByDefault))
			insertRows(t, c, "tickets", 10)
			exec(t, c, `DELETE FROM "tickets" WHERE "id" >= 6`)

			expanded(t, c, op)

			if sql := recordedSQL(t, c); !strings.Contains(sql, "AUTOINCREMENT") {
				t.Errorf("the rebuild dropped AUTOINCREMENT from the identity column:\n%s", sql)
			}

			exec(t, c, `INSERT INTO "tickets" ("title") VALUES ('after')`)

			if got := nextID(t, c, "tickets", "after"); got != "11" {
				t.Errorf("after the rebuild the next id was %s, want 11", got)
			}
		})
	}

	t.Log("alter_column edits the one item it names: the identity column's own INTEGER PRIMARY KEY")
	t.Log("AUTOINCREMENT rides through in the constraints the rebuild copies, counter and all.")
}

func TestRenamingTheIdentityColumnKeepsTheRowidAliasAndTheCounter(t *testing.T) {
	c := openFile(t)

	apply(t, c, identityKey(t, ir.IdentityByDefault))
	insertRows(t, c, "tickets", 10)
	exec(t, c, `DELETE FROM "tickets" WHERE "id" >= 6`)

	apply(t, c, ir.RenameColumn{Table: "tickets", From: "id", To: "ident"})

	if sql := recordedSQL(t, c); !strings.Contains(sql, "AUTOINCREMENT") {
		t.Errorf("the rename dropped AUTOINCREMENT:\n%s", sql)
	}

	exec(t, c, `INSERT INTO "tickets" ("title") VALUES ('after')`)

	if got := value(t, read(t, c, `SELECT "ident" FROM "tickets" WHERE "title" = 'after'`)); got != "11" {
		t.Errorf("after renaming the identity column the next id was %s, want 11", got)
	}

	t.Log("RENAME COLUMN is native and keyed by table name, so the counter in sqlite_sequence stays.")
}
