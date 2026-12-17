package driver

import (
	"context"
	"math"
	"testing"

	"github.com/tosunlab/migr/internal/diff"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// A stand-alone sequence holds a value no snapshot records, so the claims held here are about how
// it counts: a definition written reads back as the one asked for, its neutral defaults included
// (MariaDB's own differ from PostgreSQL's, so a driver that leaves one to the engine fails here); a
// restated definition reads back too and its inverse restores the first; a drop comes back from what
// it recorded; and a table can take a dropped sequence's name and give it back, which is the order
// the differ puts the two in.

// sequenceName is the sequence the leg counts with, and the name its table later takes.
func (s Diff) sequenceName() string { return s.Prefix + "_numbers" }

// descendingName is the sequence the leg counts down with.
func (s Diff) descendingName() string { return s.Prefix + "_countdown" }

// withSequences is the empty schema holding the given sequences.
func withSequences(sequences ...schema.Sequence) schema.Snapshot {
	return schema.Snapshot{Sequences: sequences}
}

// checkSequences builds sequences through the differ, restates one, drops them, and swaps one for a table of its name.
func (s Diff) checkSequences(t *testing.T) {
	s.clear(context.WithoutCancel(t.Context()))
	s.clearSequences(context.WithoutCancel(t.Context()))
	t.Cleanup(func() { s.clearSequences(context.WithoutCancel(t.Context())) })

	probe := ir.CreateSequence{Sequence: s.sequenceName()}
	if !s.Conn.Capabilities().Resolve(probe).Allowed() {
		if _, err := s.Driver.Compile(probe); err == nil {
			t.Error("the verdict refuses a sequence and the compiler builds one anyway")
		}

		return
	}

	numbers := schema.Sequence{Name: s.sequenceName(), SequenceDef: schema.SequenceDef{
		Max: new(int64(math.MaxInt64))}}
	countdown := schema.Sequence{Name: s.descendingName(), SequenceDef: schema.SequenceDef{
		Increment: new(int64(-3)), Min: new(int64(-1000))}}

	built := withSequences(numbers, countdown)
	s.checkThereAndBack(t, "building the sequences", schema.Snapshot{}, built)
	s.perform(t, "building the sequences", s.proposed(t, "building the sequences", schema.Snapshot{},
		built, diff.Renames{}))

	restated := withSequences(schema.Sequence{Name: s.sequenceName(), SequenceDef: schema.SequenceDef{
		Increment: new(int64(7)), Max: new(int64(5000)), Cache: new(int64(10)), Cycle: true}}, countdown)
	s.checkThereAndBack(t, "restating a sequence", built, restated)

	s.checkThereAndBack(t, "dropping the sequences", built, schema.Snapshot{})

	named := withSequences(countdown)
	named.Tables = []schema.Table{{Name: s.sequenceName(),
		Columns: []schema.Column{{Name: keyColumn, Type: logical(t, "int64")}}}}
	s.checkThereAndBack(t, "a table taking a sequence's name", built, named)
}

// checkThereAndBack moves the engine from one schema to another through the differ and back through the derived inverse, comparing each.
func (s Diff) checkThereAndBack(t *testing.T, way string, from, to schema.Snapshot) {
	t.Helper()

	ops := s.proposed(t, way, from, to, diff.Renames{})
	s.perform(t, way, ops)
	s.compare(t, way, to)

	back, err := ir.ReverseAll(ops)
	if err != nil {
		t.Fatalf("deriving the inverse of %s: %v", way, err)
	}

	s.perform(t, "undoing "+way, back)
	s.compare(t, "undoing "+way, from)
}

// clearSequences drops what the sequence leg leaves: its two sequences, and the table that takes one's name.
func (s Diff) clearSequences(ctx context.Context) {
	for _, op := range []ir.Operation{
		ir.DropTable{Table: s.sequenceName()},
		ir.DropSequence{Sequence: s.sequenceName()},
		ir.DropSequence{Sequence: s.descendingName()},
	} {
		stmts, err := s.Driver.Compile(op)
		if err != nil {
			continue
		}

		for _, stmt := range stmts {
			_ = s.Conn.Exec(ctx, stmt)
		}
	}
}
