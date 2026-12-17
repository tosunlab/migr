package engine

import (
	"fmt"

	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// statedCreateSequence reports a name this schema already gives a table, view or sequence.
func statedCreateSequence(op ir.CreateSequence, live *schema.Snapshot) []string {
	claims := []struct {
		element string
		held    bool
	}{
		{"sequence", has(live.Sequence(op.Sequence))},
		{"table", has(live.Table(op.Sequence))},
		{"view", has(live.View(op.Sequence))},
	}

	for _, claim := range claims {
		if claim.held {
			return []string{fmt.Sprintf("this schema already holds a %s %q, whose name a sequence "+
				"cannot share", claim.element, op.Sequence)}
		}
	}

	return nil
}

// has reports the second of a lookup's two answers, whether anything was found.
func has[T any](_ T, held bool) bool {
	return held
}

// statedDropSequence reports a sequence not there, or one counting otherwise than recorded or beyond what a recreate restores.
func statedDropSequence(op ir.DropSequence, live *schema.Snapshot) []string {
	sequence, held := live.Sequence(op.Sequence)
	if !held {
		return absent("sequence", op.Sequence)
	}

	if op.From == nil {
		return nil
	}

	found := describeSequenceDef(sequence, *op.From)

	if sequence.Beyond != nil {
		found = append(found, fmt.Sprintf("the sequence is one create_sequence cannot recreate: %s",
			sequence.Beyond.Detail))
	}

	return found
}

// statedAlterSequence reports a sequence not there, one beyond what a restatement keeps, or one counting otherwise than recorded.
func statedAlterSequence(op ir.AlterSequence, live *schema.Snapshot) []string {
	sequence, held := live.Sequence(op.Sequence)
	if !held {
		return absent("sequence", op.Sequence)
	}

	var found []string

	if sequence.Beyond != nil {
		found = append(found, fmt.Sprintf("the sequence is one alter_sequence cannot restate without "+
			"changing what it is, so neither it nor its inverse would put it back: %s", sequence.Beyond.Detail))
	}

	if op.From == nil {
		return found
	}

	return append(found, describeSequenceDef(sequence, *op.From)...)
}

// describeSequenceDef reports a live sequence counting otherwise than its recorded definition says.
func describeSequenceDef(sequence schema.Sequence, recorded ir.SequenceDef) []string {
	if sequence.SequenceDef.Equal(recorded) {
		return nil
	}

	held := schema.Snapshot{Sequences: []schema.Sequence{{Name: sequence.Name,
		SequenceDef: sequence.SequenceDef}}}
	stated := schema.Snapshot{Sequences: []schema.Sequence{{Name: sequence.Name, SequenceDef: recorded}}}

	return []string{fmt.Sprintf("its recorded definition (%s) is not how the sequence counts (%s)",
		schema.Render(stated), schema.Render(held))}
}
