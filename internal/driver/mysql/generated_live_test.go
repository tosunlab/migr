//go:build integration

package mysql

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/ir"
)

func TestGeneratedColumnsWithAStringLiteralRoundTrip(t *testing.T) {
	eachServer(t, func(t *testing.T, s server, c *mysqlConn) {
		table := uniqueName(t) + "_gc"

		dropLater(t, c, table)
		drop(t.Context(), c, table)

		apply(t, c, ir.CreateTable{Table: table, Columns: []ir.Column{
			{Name: "id", Type: liveType(t, "int64")},
			{Name: "a", Type: liveType(t, "string(64)"), Nullable: true},
		}, PrimaryKey: []string{"id"}})

		for name, storage := range map[string]ir.Storage{
			"stored":  ir.StorageStored,
			"virtual": ir.StorageVirtual,
		} {
			t.Run(name, func(t *testing.T) {
				column := ir.Column{Name: name + "_value", Type: liveType(t, "string(80)"),
					Nullable: true, Generated: &ir.Generated{Expression: "concat(`a`, 'x')",
						Storage: storage}}

				if !c.Capabilities().Resolve(ir.AddColumn{Table: table, Column: column}).Allowed() {
					t.Fatalf("%s generated columns are refused, and both servers build a nullable one",
						name)
				}

				checkGeneratedFixedPoint(t, c, table, column)
			})
		}
	})
}

func TestAGeneratedExpressionHoldingAQuoteIsMarkedRatherThanReportedBroken(t *testing.T) {
	eachServer(t, func(t *testing.T, s server, c *mysqlConn) {
		table := uniqueName(t) + "_gq"

		dropLater(t, c, table)
		drop(t.Context(), c, table)

		apply(t, c, ir.CreateTable{Table: table, Columns: []ir.Column{
			{Name: "id", Type: liveType(t, "int64")},
			{Name: "a", Type: liveType(t, "string(64)"), Nullable: true},
			{Name: "name", Type: liveType(t, "string(64)"), Nullable: true},
		}, PrimaryKey: []string{"id"}})

		plain, err := sql.Open("mysql", s.dsnFor())
		if err != nil {
			t.Fatalf("opening a session with the server's default sql_mode: %v", err)
		}

		t.Cleanup(func() { _ = plain.Close() })

		for _, statement := range []string{
			"ALTER TABLE " + quote(table) + " ADD COLUMN g varchar(80) " + collateClause() +
				" GENERATED ALWAYS AS (concat(`a`, 'it''s')) STORED",
			"ALTER TABLE " + quote(table) + " ADD COLUMN r varchar(80) " + collateClause() +
				" GENERATED ALWAYS AS (replace(`name`, '''', '')) VIRTUAL",
		} {
			if _, err := plain.ExecContext(t.Context(), statement); err != nil {
				t.Fatalf("creating a quote-expression generated column: %v", err)
			}
		}

		read := tableIn(t, introspect(t, c), table)

		for _, name := range []string{"g", "r"} {
			column := columnIn(t, read, name)
			if column.Generated != nil {
				t.Errorf("%s read back as a clean generated column %q, but its expression holds a "+
					"quote this session cannot spell back", name, column.Generated.Expression)
			}

			if column.Beyond == nil {
				t.Errorf("%s is neither generated nor marked beyond, so a differ would act on it", name)
			}
		}

		t.Log("A string literal with a quote in the generation expression is stored escaped -- with")
		t.Log("backslashes on both servers -- which this session's NO_BACKSLASH_ESCAPES cannot re-feed.")
		t.Log("Marking it keeps a differ from recording a from that would not parse.")
	})
}

// checkGeneratedFixedPoint adds a generated column, reads it back, and rebuilds it from the text the engine returned.
func checkGeneratedFixedPoint(t *testing.T, c *mysqlConn, table string, column ir.Column) {
	t.Helper()

	applyOps(t, c, ir.Operations{ir.AddColumn{Table: table, Column: column}})

	got := columnIn(t, tableIn(t, introspect(t, c), table), column.Name)
	if got.Generated == nil {
		t.Fatalf("the column read back as not generated: %+v", got)
	}

	if got.Generated.Stored != (column.Generated.Storage == ir.StorageStored) {
		t.Errorf("the column read back stored=%v, want stored=%v", got.Generated.Stored,
			column.Generated.Storage == ir.StorageStored)
	}

	if got.Default != nil {
		t.Errorf("the generated column read back with a default: %+v", got.Default)
	}

	if got.Beyond != nil {
		t.Errorf("the generated column is marked beyond %q", got.Beyond.Detail)
	}

	if strings.Contains(got.Generated.Expression, `\`) {
		t.Errorf("the generation expression read back still escaped: %q", got.Generated.Expression)
	}

	from := column
	from.Nullable = got.Nullable
	from.Generated = &ir.Generated{Expression: got.Generated.Expression, Storage: column.Generated.Storage}
	drop := ir.DropColumn{Table: table, Column: column.Name, From: pointerToColumn(from)}
	applyOps(t, c, ir.Operations{drop})

	rebuilt, err := drop.Reverse()
	if err != nil {
		t.Fatalf("deriving the inverse of dropping the generated column: %v", err)
	}

	applyOps(t, c, ir.Operations{rebuilt})

	if again := columnIn(t, tableIn(t, introspect(t, c), table), column.Name); !again.Equal(got) {
		t.Errorf("the rebuilt generated column read back as %+v, want %+v", again, got)
	}
}
