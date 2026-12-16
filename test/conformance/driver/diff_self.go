package driver

import (
	"context"
	"slices"
	"testing"

	"github.com/tosunlab/migr/internal/diff"
	"github.com/tosunlab/migr/internal/fold"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// managerColumn names the self-rename leg's referencing column, which points at its own table's key.
const managerColumn = "manager_id"

// renamedTreeKey names the self-rename leg's key column once the rename has moved it.
const renamedTreeKey = "node_id"

// tree names the table the self-rename leg builds, whose foreign key references its own key.
func (s Diff) tree() string { return s.Prefix + "_tree" }

// treeFixture builds a table whose foreign key references the table's own key column.
func (s Diff) treeFixture(t *testing.T) ir.Operations {
	return ir.Operations{
		ir.CreateTable{Table: s.tree(), Columns: []ir.Column{
			{Name: keyColumn, Type: parse(t, "int64")},
			{Name: managerColumn, Type: parse(t, "int64"), Nullable: true},
		}, PrimaryKey: []string{keyColumn}},
		ir.AddForeignKey{Table: s.tree(), Name: s.named("tree_fk"),
			Columns:         []string{managerColumn},
			ReferencesTable: s.tree(), ReferencesColumns: []string{keyColumn},
			OnDelete: ir.ActionSetNull},
	}
}

// checkSelfRenamed renames the column a table's own foreign key references, and runs it both ways.
func (s Diff) checkSelfRenamed(t *testing.T) {
	s.clear(context.WithoutCancel(t.Context()))

	built := s.treeFixture(t)
	s.perform(t, "the self-referencing table", built)

	before := s.read(t)
	after := keyRenamed(before, s.tree(), keyColumn, renamedTreeKey)
	confirmed := diff.Renames{Columns: []diff.ColumnRename{
		{Table: s.tree(), From: keyColumn, To: renamedTreeKey}}}

	ops := s.proposed(t, "self rename", before, after, confirmed)
	if got := kindsOf(ops); !slices.Equal(got, []ir.Kind{ir.KindRenameColumn}) {
		t.Fatalf("renaming the column a table's own foreign key references took %v, want only "+
			"the rename", got)
	}

	s.perform(t, "the self rename", ops)
	s.compare(t, "the self rename", after)
	s.checkProjects(t, "the self-referencing table and its rename", append(built, ops...))

	undo, err := ir.ReverseAll(ops)
	if err != nil {
		t.Fatalf("deriving the inverse of the self rename: %v", err)
	}

	s.perform(t, "the derived inverse of the self rename", undo)
	s.compare(t, "the derived inverse of the self rename", before)
}

// checkProjects asserts a list folded forward is the schema this engine holds after running it.
func (s Diff) checkProjects(t *testing.T, way string, ops ir.Operations) {
	t.Helper()

	live := s.read(t)

	projected, unfoldable := fold.Forward(schema.Snapshot{}, ops)
	for _, one := range unfoldable {
		t.Fatalf("%s will not fold: %s", way, one.Describe())
	}

	proposed, refused := diff.Diff(live, fold.Comparable(live, projected), diff.Renames{})

	for _, one := range proposed {
		t.Errorf("a projection of %s proposes %s against what this engine made of it", way,
			one.Kind())
	}

	for _, one := range refused {
		t.Errorf("a projection of %s is refused against what this engine made of it: %s", way,
			one.Describe())
	}
}

// keyRenamed returns a snapshot with one table's column renamed everywhere that table names it.
func keyRenamed(held schema.Snapshot, table, from, to string) schema.Snapshot {
	renamed := held.Canonical()

	for i := range renamed.Tables {
		if renamed.Tables[i].Name != table {
			continue
		}

		renamed.Tables[i] = keyRenamedIn(renamed.Tables[i], from, to)
	}

	return renamed.Canonical()
}

// keyRenamedIn returns a table with a column renamed in its columns, its key and its own references.
func keyRenamedIn(table schema.Table, from, to string) schema.Table {
	table.Columns = renamedColumnIn(table.Columns, from, to)

	if table.PrimaryKey != nil {
		key := *table.PrimaryKey
		key.Columns = renamedNames(key.Columns, from, to)
		table.PrimaryKey = &key
	}

	keys := slices.Clone(table.ForeignKeys)
	for i := range keys {
		keys[i].Columns = renamedNames(keys[i].Columns, from, to)
		if keys[i].ReferencesTable == table.Name {
			keys[i].ReferencesColumns = renamedNames(keys[i].ReferencesColumns, from, to)
		}
	}

	table.ForeignKeys = keys

	return table
}

// renamedNames returns a name list with one of them replaced, in the order it holds them.
func renamedNames(names []string, from, to string) []string {
	renamed := slices.Clone(names)
	for i, one := range renamed {
		if one == from {
			renamed[i] = to
		}
	}

	return renamed
}
