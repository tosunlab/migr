package driver

import (
	"context"
	"testing"

	"github.com/tosunlab/migr/internal/diff"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// An enum column is the one logical type whose storage an engine may keep as an object of its own:
// PostgreSQL holds one as a CREATE TYPE, which its driver owns on the column's behalf. So the claims
// held here are the ones that object could break -- a table built, dropped and built again does not
// trip over a type left behind; a label appended and a label removed each read back as the list
// asked for; and a dropped enum column comes back from what its drop recorded.
//
// Each claim is held where the engine reads an enum back as one. SQLite keeps one as text and reads
// it as text, which is a different, measured answer that the snapshot fixture's inexactTypes records.

// enumTable is the table every enum claim is made on.
func (s Diff) enumTable() string { return s.Prefix + "_states" }

// enumTypes are the three label lists the leg moves between.
func enumTypes(t *testing.T) (pair, appended, single schema.Type) {
	return parse(t, "enum(open,closed)"), parse(t, "enum(open,closed,held)"), parse(t, "enum(open)")
}

// enumCreate is the table the leg builds, its enum column holding the given labels.
func (s Diff) enumCreate(t *testing.T, labels schema.Type) ir.CreateTable {
	return ir.CreateTable{Table: s.enumTable(), PrimaryKey: []string{keyColumn}, Columns: []ir.Column{
		{Name: keyColumn, Type: parse(t, "int64")},
		{Name: "state", Type: labels, Nullable: true},
	}}
}

// checkEnumColumns builds, drops and rebuilds an enum column, changes its labels both ways, and drops it and back.
func (s Diff) checkEnumColumns(t *testing.T) {
	pair, appended, single := enumTypes(t)
	create := s.enumCreate(t, pair)

	s.clear(context.WithoutCancel(t.Context()))

	if !s.Conn.Capabilities().Resolve(create).Allowed() {
		if _, err := s.Driver.Compile(create); err == nil {
			t.Error("the verdict refuses an enum column and the compiler builds one anyway")
		}

		return
	}

	s.perform(t, "the enum table", ir.Operations{create})

	built := s.read(t)
	if !s.readsEnum(built, pair) {
		t.Logf("this engine reads an enum column back as something else, so no enum claim is made here")

		return
	}

	s.checkEnumRebuilt(t, built)
	s.checkEnumRelabeled(t, built, appended)
	s.checkEnumRelabeled(t, built, single)
	s.checkEnumColumnDropped(t, built)
}

// readsEnum reports whether the engine read the enum column back as exactly the labels it was built with.
func (s Diff) readsEnum(held schema.Snapshot, labels schema.Type) bool {
	table, _ := held.Table(s.enumTable())
	column, _ := table.Column("state")
	logical, exact := column.Type.Logical()

	return exact && logical.Equal(labels)
}

// checkEnumRebuilt drops the table through the differ and builds it again, which a type left behind would refuse.
func (s Diff) checkEnumRebuilt(t *testing.T, built schema.Snapshot) {
	t.Helper()

	without := built.Canonical()
	without.Tables = nil

	away := s.proposed(t, "enum table away", built, without, diff.Renames{})
	s.perform(t, "dropping the enum table", away)

	back, err := ir.ReverseAll(away)
	if err != nil {
		t.Fatalf("deriving the inverse of dropping the enum table: %v", err)
	}

	s.perform(t, "building the enum table again from what its drop recorded", back)
	s.compare(t, "building the enum table again from what its drop recorded", built)
}

// checkEnumRelabeled moves the column to another label list through the differ, then back through the inverse.
func (s Diff) checkEnumRelabeled(t *testing.T, built schema.Snapshot, labels schema.Type) {
	t.Helper()

	target := s.withEnum(t, built, labels)

	ops := s.proposed(t, "relabeling to "+labels.String(), built, target, diff.Renames{})
	s.perform(t, "relabeling to "+labels.String(), ops)
	s.compare(t, "relabeling to "+labels.String(), target)

	back, err := ir.ReverseAll(ops)
	if err != nil {
		t.Fatalf("deriving the inverse of relabeling to %s: %v", labels, err)
	}

	s.perform(t, "relabeling back from "+labels.String(), back)
	s.compare(t, "relabeling back from "+labels.String(), built)
}

// withEnum returns the schema with the enum column read as another label list, as the engine would read it.
func (s Diff) withEnum(t *testing.T, built schema.Snapshot, labels schema.Type) schema.Snapshot {
	t.Helper()

	target := built.Canonical()

	for i := range target.Tables {
		if target.Tables[i].Name != s.enumTable() {
			continue
		}

		for j := range target.Tables[i].Columns {
			if target.Tables[i].Columns[j].Name == "state" {
				held, err := schema.ExactType(labels, target.Tables[i].Columns[j].Type.Native())
				if err != nil {
					t.Fatalf("the label list %s is not one a snapshot can hold: %v", labels, err)
				}

				target.Tables[i].Columns[j].Type = held
			}
		}
	}

	return target
}

// checkEnumColumnDropped drops the enum column through the differ and adds it back from what the drop recorded.
func (s Diff) checkEnumColumnDropped(t *testing.T, built schema.Snapshot) {
	t.Helper()

	without := built.Canonical()
	for i := range without.Tables {
		if without.Tables[i].Name == s.enumTable() {
			without.Tables[i].Columns = withoutColumn(without.Tables[i].Columns, "state")
		}
	}

	away := s.proposed(t, "enum column away", built, without, diff.Renames{})
	s.perform(t, "dropping the enum column", away)

	back, err := ir.ReverseAll(away)
	if err != nil {
		t.Fatalf("deriving the inverse of dropping the enum column: %v", err)
	}

	s.perform(t, "adding the enum column back from what its drop recorded", back)
	s.compare(t, "adding the enum column back from what its drop recorded", built)
}
