package sqlite

import (
	"errors"
	"testing"

	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

func TestGeneratedExpressionReadsThroughTypesQuotesCommentsAndLiterals(t *testing.T) {
	for _, one := range []struct {
		name       string
		definition string
		want       string
	}{
		{"a stored expression", `"c" integer GENERATED ALWAYS AS (n * 2) STORED`, "n * 2"},
		{"a bare AS virtual expression", `"c" integer AS (n + 1) VIRTUAL`, "n + 1"},
		{"a type with parentheses is stepped over", `"c" decimal(10,2) GENERATED ALWAYS AS (price * qty) STORED`, "price * qty"},
		{"a quoted column name holding AS is not the keyword", `"weird as" integer GENERATED ALWAYS AS (a) STORED`, "a"},
		{"a column named like the keyword", `"as" integer GENERATED ALWAYS AS ("as" + 1) STORED`, `"as" + 1`},
		{"nested parentheses stay inside the expression", `"c" integer GENERATED ALWAYS AS (coalesce(a, b)) STORED`, "coalesce(a, b)"},
		{"a trailing comment is stripped", "\"c\" integer GENERATED ALWAYS AS (a + b -- note\n) STORED", "a + b"},
		{"a string literal holding AS ( is preserved", `"c" text GENERATED ALWAYS AS (x || 'AS (') VIRTUAL`, `x || 'AS ('`},
	} {
		t.Run(one.name, func(t *testing.T) {
			got, ok := generatedExpression(one.definition)
			if !ok {
				t.Fatalf("no expression read out of %q", one.definition)
			}

			if got != one.want {
				t.Errorf("the expression read back as %q, want %q", got, one.want)
			}
		})
	}

	if _, ok := generatedExpression(`"c" integer NOT NULL`); ok {
		t.Errorf("a written column reported a generated expression")
	}
}

func TestGeneratedColumnsRoundTripThroughBothCreatePaths(t *testing.T) {
	for _, storage := range []struct {
		name   string
		value  ir.Storage
		stored bool
	}{
		{"stored", ir.StorageStored, true},
		{"virtual", ir.StorageVirtual, false},
	} {
		generated := ir.Column{Name: "doubled", Type: mustType(t, "int64"), Nullable: true,
			Generated: &ir.Generated{Expression: "n * 2", Storage: storage.value}}

		t.Run(storage.name+" inline", func(t *testing.T) {
			c := openMemory(t)
			put(t, c, ir.CreateTable{Table: "nums", Columns: []ir.Column{
				{Name: "id", Type: mustType(t, "int64")},
				{Name: "n", Type: mustType(t, "int64")},
				generated,
			}, PrimaryKey: []string{"id"}})

			roundTripGenerated(t, c, storage.stored)
		})

		t.Run(storage.name+" added", func(t *testing.T) {
			c := openMemory(t)
			put(t, c, ir.CreateTable{Table: "nums", Columns: []ir.Column{
				{Name: "id", Type: mustType(t, "int64")},
				{Name: "n", Type: mustType(t, "int64")},
			}, PrimaryKey: []string{"id"}})
			put(t, c, ir.AddColumn{Table: "nums", Column: generated})

			roundTripGenerated(t, c, storage.stored)
		})
	}
}

// roundTripGenerated reads the generated column back, drops it, re-adds it from the recorded definition, and compares.
func roundTripGenerated(t *testing.T, c *sqliteConn, stored bool) {
	t.Helper()

	built := generatedColumnOf(t, c)
	if built.Generated == nil || built.Generated.Stored != stored ||
		built.Generated.Expression != "n * 2" || built.Beyond != nil {
		t.Fatalf("the generated column read back as %+v (generated %+v)", built, built.Generated)
	}

	from := columnFrom(built)
	put(t, c, ir.DropColumn{Table: "nums", Column: "doubled", From: &from})
	if _, held := columnHeld(t, c, "doubled"); held {
		t.Fatalf("the generated column survived its drop")
	}

	undo, err := (ir.DropColumn{Table: "nums", Column: "doubled", From: &from}).Reverse()
	if err != nil {
		t.Fatalf("reversing the drop: %v", err)
	}

	put(t, c, undo)
	if rebuilt := generatedColumnOf(t, c); !rebuilt.Equal(built) {
		t.Errorf("the generated column rebuilt from its recorded definition reads back as %+v, want %+v",
			rebuilt, built)
	}
}

// put applies an operation the way a run does: directly where it compiles, through the rebuild where it needs the database.
func put(t *testing.T, c *sqliteConn, op ir.Operation) {
	t.Helper()

	if _, err := compile(op); errors.Is(err, driver.ErrNeedsSession) {
		expanded(t, c, op)

		return
	}

	apply(t, c, op)
}

// generatedColumnOf reads the nums table back and returns its generated column, failing when absent.
func generatedColumnOf(t *testing.T, c *sqliteConn) schema.Column {
	t.Helper()

	column, held := columnHeld(t, c, "doubled")
	if !held {
		t.Fatalf("the nums table holds no column %q", "doubled")
	}

	return column
}

// columnHeld reads the nums table back and returns the column of the given name, and whether it holds one.
func columnHeld(t *testing.T, c *sqliteConn, name string) (schema.Column, bool) {
	t.Helper()

	return tableIn(t, introspect(t, c), "nums").Column(name)
}

// columnFrom records an introspected column as the definition a differ would carry in the drop of it.
func columnFrom(c schema.Column) ir.Column {
	logical, _ := c.Type.Logical()
	column := ir.Column{Name: c.Name, Type: logical, Nullable: c.Nullable}

	if c.Generated != nil {
		storage := ir.StorageVirtual
		if c.Generated.Stored {
			storage = ir.StorageStored
		}

		column.Generated = &ir.Generated{Expression: c.Generated.Expression, Storage: storage}
	}

	return column
}
