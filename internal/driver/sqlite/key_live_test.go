package sqlite

import (
	"context"
	"testing"

	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/ir"
)

// acceptsNull reports whether a table takes a row whose one named column is NULL.
func acceptsNull(t *testing.T, c *sqliteConn, table, column string) bool {
	t.Helper()

	err := c.Exec(t.Context(), driver.Statement{
		SQL: `INSERT INTO "` + table + `" ("` + column + `") VALUES (NULL)`})

	return err == nil
}

// nullableText is a text column declared nullable, which SQLite alone would let a key hold NULL in.
func nullableText(t *testing.T, name string) ir.Column {
	return ir.Column{Name: name, Type: mustType(t, "string(32)"), Nullable: true}
}

func TestAPrimaryKeyColumnRefusesNullHoweverTheKeyWasDeclared(t *testing.T) {
	forms := map[string]ir.Operations{
		"inline": {
			ir.CreateTable{Table: "codes", Columns: []ir.Column{nullableText(t, "code")},
				PrimaryKey: []string{"code"}},
		},
		"added": {
			ir.CreateTable{Table: "codes", Columns: []ir.Column{nullableText(t, "code")}},
			ir.AddPrimaryKey{Table: "codes", Name: "codes_pkey", Columns: []string{"code"}},
		},
	}

	for name, ops := range forms {
		t.Run(name, func(t *testing.T) {
			c := openFile(t)
			apply(t, c, ops[0])

			for _, op := range ops[1:] {
				expanded(t, c, op)
			}

			if acceptsNull(t, c, "codes", "code") {
				t.Error("a primary key column took a NULL")
				t.Log("SQLite alone lets a key that is not a rowid alias hold NULL, any number of")
				t.Log("times. Every other engine refuses, and migr's schema model says a key column is")
				t.Log("NOT NULL, so this driver declares it.")
			}
		})
	}
}

func TestAddingAKeyOverANullFailsAndLeavesTheTableAsItWas(t *testing.T) {
	c := openFile(t)
	exec(t, c, `CREATE TABLE "codes" ("code" text, "note" text)`)
	exec(t, c, `INSERT INTO "codes" VALUES ('a', 'kept'), (NULL, 'also kept')`)

	before := recordedSQL(t, c)

	stmts, err := c.Expand(t.Context(),
		ir.AddPrimaryKey{Table: "codes", Name: "codes_pkey", Columns: []string{"code"}})
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}

	err = c.Transact(t.Context(), func(ctx context.Context) error {
		for _, stmt := range stmts {
			if err := c.Exec(ctx, stmt); err != nil {
				return err
			}
		}

		return nil
	})
	if err == nil {
		t.Fatal("a key over a column holding NULL was added")
	}

	if after := recordedSQL(t, c); after != before {
		t.Errorf("the failed rebuild changed the schema:\nbefore:\n%s\nafter:\n%s", before, after)
	}

	if rows := count(t, c, `SELECT count(*) FROM "codes"`); rows != 2 {
		t.Errorf("the failed rebuild left %d rows, want 2", rows)
	}
}
