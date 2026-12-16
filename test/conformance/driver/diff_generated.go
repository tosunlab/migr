package driver

import (
	"context"
	"testing"

	"github.com/tosunlab/migr/internal/diff"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// A generated column's expression is engine text, so this leg holds it to the round trip rather than
// to a spelling, for checkIndexShapes' reason: built from an operation, it reads back generated and
// kept where it was asked to be; the differ records that reading when it drops the column; and the
// drop's inverse, built from nothing but the engine's own text, reads back as the same column.
//
// Each storage is tried two ways, inline in create_table and added to a table that exists, since an
// engine may build one and not the other (SQLite adds no stored column to a table it holds). Which
// apply is the driver's own declaration, and a refused one must also fail to compile.

// generatedTable is the table every generated column is built on.
func (s Diff) generatedTable() string { return s.Prefix + "_computed" }

// generatedShapes are the two storages, each a column computing from the table's key.
func generatedShapes() []*ir.Generated {
	return []*ir.Generated{
		{Expression: keyColumn + " * 2", Storage: ir.StorageStored},
		{Expression: keyColumn + " * 3", Storage: ir.StorageVirtual},
	}
}

// generatedColumn is the computed column for one storage.
func generatedColumn(t *testing.T, label string, generated *ir.Generated) ir.Column {
	return ir.Column{Name: label + "_value", Type: parse(t, "int64"), Nullable: true, Generated: generated}
}

// checkGeneratedColumns builds each storage the driver declares, inline and added, and diffs each away and back.
func (s Diff) checkGeneratedColumns(t *testing.T) {
	for _, generated := range generatedShapes() {
		label := string(generated.Storage)
		column := generatedColumn(t, label, generated)
		base := []ir.Column{{Name: keyColumn, Type: parse(t, "int64")}}

		inline := ir.CreateTable{Table: s.generatedTable(), Columns: append(base, column), PrimaryKey: []string{keyColumn}}
		s.checkGeneratedWay(t, label+" inline", nil, inline, column)

		added := ir.AddColumn{Table: s.generatedTable(), Column: column}
		bare := ir.CreateTable{Table: s.generatedTable(), Columns: base, PrimaryKey: []string{keyColumn}}
		s.checkGeneratedWay(t, label+" added", ir.Operations{bare}, added, column)
	}
}

// checkGeneratedWay runs one way of building a generated column, where the driver allows it, through the round trip.
func (s Diff) checkGeneratedWay(t *testing.T, label string, setup ir.Operations, build ir.Operation, column ir.Column) {
	t.Helper()

	s.clear(context.WithoutCancel(t.Context()))
	s.perform(t, label+" setup", setup)

	if !s.Conn.Capabilities().Resolve(build).Allowed() {
		if _, err := s.Driver.Compile(build); err == nil {
			t.Errorf("%s: the verdict refuses it and the compiler builds it anyway", label)
		}

		return
	}

	s.perform(t, label, ir.Operations{build})

	built := s.read(t)
	s.checkGeneratedRead(t, label, built, column)

	without := built.Canonical()
	for i := range without.Tables {
		if without.Tables[i].Name == s.generatedTable() {
			without.Tables[i].Columns = withoutColumn(without.Tables[i].Columns, column.Name)
		}
	}

	away := s.proposed(t, label+" away", built, without, diff.Renames{})
	s.perform(t, "dropping the "+label+" generated column", away)

	back, err := ir.ReverseAll(away)
	if err != nil {
		t.Fatalf("deriving the inverse of dropping the %s generated column: %v", label, err)
	}

	if !s.allowed(back) {
		t.Logf("%s: this driver cannot add the column back to a table it holds, so its drop is not reversible here", label)

		return
	}

	s.perform(t, "rebuilding the "+label+" generated column from its recorded definition", back)
	s.compare(t, "rebuilding the "+label+" generated column from its recorded definition", built)
}

// checkGeneratedRead asserts the engine read the column back as generated, kept where it was asked to be.
func (s Diff) checkGeneratedRead(t *testing.T, label string, built schema.Snapshot, column ir.Column) {
	t.Helper()

	table, _ := built.Table(s.generatedTable())

	held, ok := table.Column(column.Name)
	if !ok || held.Generated == nil || held.Generated.Stored != (column.Generated.Storage == ir.StorageStored) ||
		held.Default != nil || held.Beyond != nil {
		t.Errorf("the %s generated column read back as %+v", label, held)
	}
}

// allowed reports whether the driver declares every operation of a list allowed.
func (s Diff) allowed(ops ir.Operations) bool {
	for _, op := range ops {
		if !s.Conn.Capabilities().Resolve(op).Allowed() {
			return false
		}
	}

	return true
}
