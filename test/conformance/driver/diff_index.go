package driver

import (
	"context"
	"testing"

	"github.com/tosunlab/migr/internal/diff"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// A partial index's predicate and an expression index's key are engine text, so no target this
// suite could write down would read back as itself -- the reason the snapshot fixture holds no check.
// What can be held to every engine is the round trip: an index built from an operation reads back
// carrying its shape, the differ records that reading in the drop it emits, and the drop's inverse,
// built from nothing but the engine's own text, reads back as the same index. That last step is the
// fixed point a recorded definition depends on, and only a live engine can show it.
//
// Which shapes apply is the driver's own declaration: a shape whose verdict is not allowed is never
// built, and a driver must refuse it rather than build something less.

// indexShape is one index this suite builds wherever the driver declares it, and what it must read back as.
type indexShape struct {
	// label names the shape in a failure.
	label string
	// op builds it on the shaped table.
	op ir.AddIndex
}

// shapedTable is the table every index shape is built on.
func (s Diff) shapedTable() string { return s.Prefix + "_shaped" }

// indexShapes are the shapes irVersion 4 added, each over the shaped table's two columns.
func (s Diff) indexShapes() []indexShape {
	table := s.shapedTable()

	return []indexShape{
		{label: "partial", op: ir.AddIndex{Table: table, Name: s.named("live_idx"),
			Columns: []string{keyColumn}, Where: shapedColumn + " IS NOT NULL"}},
		{label: "expression", op: ir.AddIndex{Table: table, Name: s.named("lower_idx"),
			Keys: []ir.IndexKey{{Column: keyColumn}, {Expression: "lower(" + shapedColumn + ")"}}}},
		{label: "unique partial", op: ir.AddIndex{Table: table, Name: s.named("live_uq"),
			Columns: []string{shapedColumn}, Where: shapedColumn + " IS NOT NULL", Unique: true}},
		{label: "unique expression", op: ir.AddIndex{Table: table, Name: s.named("lower_uq"),
			Keys: []ir.IndexKey{{Expression: "lower(" + shapedColumn + ")"}}, Unique: true}},
	}
}

// shapedColumn is the shaped table's string column, the one each predicate and expression names.
const shapedColumn = "label"

// checkIndexShapes builds every shape the driver declares, then diffs it away and back from what the engine read.
func (s Diff) checkIndexShapes(t *testing.T) {
	s.clear(context.WithoutCancel(t.Context()))

	s.perform(t, "the shaped table", ir.Operations{
		ir.CreateTable{Table: s.shapedTable(), Columns: []ir.Column{
			{Name: keyColumn, Type: parse(t, "int64")},
			{Name: shapedColumn, Type: parse(t, "string(64)"), Nullable: true},
		}, PrimaryKey: []string{keyColumn}},
	})

	bare := s.read(t)

	for _, shape := range s.indexShapes() {
		if !s.Conn.Capabilities().Resolve(shape.op).Allowed() {
			if _, err := s.Driver.Compile(shape.op); err == nil {
				t.Errorf("%s: the verdict refuses it and the compiler builds it anyway", shape.label)
			}

			continue
		}

		s.checkIndexShape(t, shape, bare)
	}
}

// checkIndexShape builds one shape, reads it back, and runs the differ's drop of it and that drop's inverse.
func (s Diff) checkIndexShape(t *testing.T, shape indexShape, bare schema.Snapshot) {
	t.Helper()

	s.perform(t, shape.label+" index", ir.Operations{shape.op})

	built := s.read(t)
	s.checkShapeRead(t, shape, built)

	away := s.proposed(t, shape.label+" away", built, bare, diff.Renames{})
	s.perform(t, "dropping the "+shape.label+" index", away)
	s.compare(t, "dropping the "+shape.label+" index", bare)

	back, err := ir.ReverseAll(away)
	if err != nil {
		t.Fatalf("deriving the inverse of dropping the %s index: %v", shape.label, err)
	}

	s.perform(t, "rebuilding the "+shape.label+" index from its recorded definition", back)
	s.compare(t, "rebuilding the "+shape.label+" index from its recorded definition", built)

	s.perform(t, "removing the "+shape.label+" index", away)
}

// checkShapeRead asserts the engine read the index back carrying the shape it was built with.
func (s Diff) checkShapeRead(t *testing.T, shape indexShape, built schema.Snapshot) {
	t.Helper()

	table, _ := built.Table(s.shapedTable())

	for _, index := range table.Indexes {
		if index.Name != shape.op.Name {
			continue
		}

		if (shape.op.Where != "") != (index.Where != "") || (len(shape.op.Keys) > 0) != (len(index.Keys) > 0) ||
			shape.op.Unique != index.Unique || index.Beyond != nil {
			t.Errorf("the %s index read back as %+v", shape.label, index)
		}

		return
	}

	t.Errorf("the %s index is not among the indexes this engine read back: %+v", shape.label, table.Indexes)
}
