package driver

import (
	"context"
	"testing"

	"github.com/tosunlab/migr/internal/diff"
	"github.com/tosunlab/migr/internal/ir"
)

// Column names the only-column leg replaces one with the other, under no rename.
const (
	onlyColumn     = "label"
	replacedColumn = "name"
)

// soleTable names the table the only-column leg builds, which holds exactly one column.
func (s Diff) soleTable() string { return s.Prefix + "_sole" }

// checkOnlyColumnReplaced asks the differ to swap a table's only column for another, both ways.
func (s Diff) checkOnlyColumnReplaced(t *testing.T) {
	s.clear(context.WithoutCancel(t.Context()))

	s.perform(t, "the one-column table", ir.Operations{
		ir.CreateTable{Table: s.soleTable(), Columns: []ir.Column{
			{Name: onlyColumn, Type: parse(t, "text"), Nullable: true}}},
	})

	before := s.read(t)
	after := before.Canonical()
	after.Tables[0].Columns = renamedColumnIn(after.Tables[0].Columns, onlyColumn, replacedColumn)

	ops := s.proposed(t, "only-column", before, after, diff.Renames{})
	s.perform(t, "replacing a table's only column", ops)
	s.compare(t, "replacing a table's only column", after)

	undo, err := ir.ReverseAll(ops)
	if err != nil {
		t.Fatalf("deriving the inverse of replacing a table's only column: %v", err)
	}

	s.perform(t, "the derived inverse of replacing a table's only column", undo)
	s.compare(t, "the derived inverse of replacing a table's only column", before)
}
