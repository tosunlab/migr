package engine

import (
	"slices"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

func TestARecordedSequenceDefinitionIsJudgedAgainstHowTheLiveOneCounts(t *testing.T) {
	live := &schema.Snapshot{Sequences: []schema.Sequence{
		{Name: "invoice_numbers", SequenceDef: schema.SequenceDef{Start: new(int64(1000))}},
		{Name: "narrow", Beyond: &schema.Unrepresented{Detail: "it is an int32 sequence"}},
	}}

	cases := []struct {
		name string
		op   ir.Operation
		says string
	}{
		{"a drop recording another start", ir.DropSequence{Sequence: "invoice_numbers",
			From: &ir.SequenceDef{Start: new(int64(1))}}, "is not how the sequence counts"},
		{"an alter recording another start", ir.AlterSequence{Sequence: "invoice_numbers",
			Set: ir.SequenceDef{Cycle: true}, From: &ir.SequenceDef{}}, "is not how the sequence counts"},
		{"a drop of one a recreate cannot restore", ir.DropSequence{Sequence: "narrow",
			From: &ir.SequenceDef{}}, "it is an int32 sequence"},
		{"a restatement of one it would change", ir.AlterSequence{Sequence: "narrow",
			Set: ir.SequenceDef{Cycle: true}, From: &ir.SequenceDef{}}, "it is an int32 sequence"},
	}

	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			found := Unrestorable(ir.Operations{one.op}, live)

			if !slices.ContainsFunc(found, func(d Disagreement) bool {
				return d.Sense == SenseStated && strings.Contains(d.Detail, one.says)
			}) {
				t.Errorf("the disagreements %v say nothing about %q", details(found), one.says)
			}
		})
	}

	held := ir.Operations{
		ir.DropSequence{Sequence: "invoice_numbers", From: &ir.SequenceDef{Start: new(int64(1000)),
			Increment: new(int64(1)), Cache: new(int64(1))}},
	}

	if found := Unrestorable(held, live); len(found) != 0 {
		t.Errorf("a recorded definition spelling out the live one's defaults was refused: %v",
			details(found))
	}
}
