package migr

import (
	"context"
	"errors"
	"math"
	"testing"
)

func TestAStatedEngineExtremeCountsAsLeavingTheBoundOut(t *testing.T) {
	cases := []struct {
		name string
		set  SequenceDef
		from SequenceDef
	}{
		{"an ascending max at the top of int64",
			SequenceDef{Max: Count(math.MaxInt64)}, SequenceDef{}},
		{"a descending min at the bottom of int64",
			SequenceDef{Increment: Count(-1), Min: Count(math.MinInt64)},
			SequenceDef{Increment: Count(-1)}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			op := AlterSequence{Sequence: "s", Set: c.set, From: &c.from}

			if err := op.check(); !errors.Is(err, errSameSequence) {
				t.Errorf("stating the engine's own extreme should change nothing, got %v", err)
			}
		})
	}
}

func TestSequenceAttributesTravelAsDecimalStrings(t *testing.T) {
	op := CreateSequence{Sequence: "counter", SequenceDef: SequenceDef{
		Start: Count(1000), Increment: Count(-5), Min: Count(-100), Max: Count(1000000000000),
		Cache: Count(20), Cycle: true,
	}}

	document, err := documentOf(op)
	if err != nil {
		t.Fatalf("a fully stated sequence is refused: %v", err)
	}

	want := `{"op":"create_sequence","sequence":"counter","start":"1000","increment":"-5",` +
		`"min":"-100","max":"1000000000000","cache":"20","cycle":true}`
	if string(document) != want {
		t.Errorf("the sequence does not emit its attributes as decimal strings\n got %s\nwant %s",
			document, want)
	}
}

func TestADescendingSequenceCountsDownWithoutStatedBounds(t *testing.T) {
	op := CreateSequence{Sequence: "countdown", SequenceDef: SequenceDef{Increment: Count(-1)}}

	document, err := documentOf(op)
	if err != nil {
		t.Fatalf("a descending sequence is refused: %v", err)
	}

	want := `{"op":"create_sequence","sequence":"countdown","increment":"-1"}`
	if string(document) != want {
		t.Errorf("a descending sequence does not emit its one stated attribute\n got %s\nwant %s",
			document, want)
	}
}

func TestTheBuilderRecordsThePriorDefinitionOfanAlter(t *testing.T) {
	built := newSchema(nil, version, Up, ModeApply).
		Sequence("invoice_numbers").
		Alter(SequenceDef{Max: Count(9000)}).
		Was(SequenceDef{Max: Count(5000)}).build.ops[0]

	want := AlterSequence{Sequence: "invoice_numbers", Set: SequenceDef{Max: Count(9000)},
		From: &SequenceDef{Max: Count(5000)}}

	assertSameBytes(t, built, want)
}

func TestADeclarationMayCreateASequence(t *testing.T) {
	recorded := 0
	s := newSchema(counting{recorded: &recorded}, version, Up, ModeApply)

	declare := func(ctx context.Context, s *Schema) error {
		return s.Sequence("invoice_numbers").
			Create(SequenceDef{Start: Count(1000), Cache: Count(20)}).Apply(ctx)
	}

	if err := declare(t.Context(), s); err != nil {
		t.Fatalf("a declaration could not create a sequence: %v", err)
	}

	if recorded != 1 {
		t.Errorf("the declaration emitted %d operations, want 1", recorded)
	}
}
