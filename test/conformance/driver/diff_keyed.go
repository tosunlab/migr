package driver

import (
	"context"
	"testing"

	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// plainColumn names the key-tightening leg's column that no key covers.
const plainColumn = "plain"

// keyedTable names the table the key-tightening leg builds, under the prefix the caller gave.
func (s Diff) keyedTable() string { return s.Prefix + "_keyed" }

// keyedColumns are a key column declared nullable and a plain column that stays nullable.
func keyedColumns(t *testing.T) []ir.Column {
	return []ir.Column{
		{Name: keyColumn, Type: parse(t, "int64"), Nullable: true},
		{Name: plainColumn, Type: parse(t, "int64"), Nullable: true},
	}
}

// checkKeyTightens holds every engine and the projection to a key column being NOT NULL.
func (s Diff) checkKeyTightens(t *testing.T) {
	forms := []struct {
		name string
		ops  ir.Operations
	}{
		{"an inline primary key over a nullable column", ir.Operations{
			ir.CreateTable{Table: s.keyedTable(), Columns: keyedColumns(t),
				PrimaryKey: []string{keyColumn}},
		}},
		{"an added primary key over a nullable column", ir.Operations{
			ir.CreateTable{Table: s.keyedTable(), Columns: keyedColumns(t)},
			ir.AddPrimaryKey{Table: s.keyedTable(), Name: s.named("keyed_pk"),
				Columns: []string{keyColumn}},
		}},
	}

	for _, form := range forms {
		s.clear(context.WithoutCancel(t.Context()))
		s.perform(t, form.name, form.ops)

		live := s.read(t)
		s.checkNullability(t, form.name, live, keyColumn, false)
		s.checkNullability(t, form.name, live, plainColumn, true)
		s.checkProjects(t, form.name, form.ops)
	}
}

// checkNullability asserts one column of the key-tightening leg's table reads back as expected.
func (s Diff) checkNullability(t *testing.T, way string, live schema.Snapshot, name string,
	nullable bool,
) {
	t.Helper()

	table, held := live.Table(s.keyedTable())
	if !held {
		t.Fatalf("%s: this engine holds no table %q", way, s.keyedTable())
	}

	column, carries := table.Column(name)
	if !carries {
		t.Fatalf("%s: this engine holds no column %q", way, name)
	}

	if column.Nullable != nullable {
		t.Errorf("%s: column %q reads back nullable=%v, want %v", way, name, column.Nullable,
			nullable)
	}
}
