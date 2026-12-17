package diff

import (
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// planSequences emits what the two schemas' stand-alone sequences differ by.
func (d *differ) planSequences() {
	for _, sequence := range d.from.Sequences {
		if _, kept := d.to.Sequence(sequence.Name); !kept {
			d.dropSequence(sequence)
		}
	}

	for _, sequence := range d.to.Sequences {
		before, existed := d.from.Sequence(sequence.Name)
		if !existed {
			d.createSequence(sequence)

			continue
		}

		if before.Equal(sequence) {
			continue
		}

		d.alterSequence(before, sequence)
	}
}

// createSequence emits a sequence the target schema holds and this one does not.
func (d *differ) createSequence(sequence schema.Sequence) {
	if marked := markedBeyond(sequence.Beyond); marked != "" {
		d.refuse(ir.KindCreateSequence, sequence.Name, marked)

		return
	}

	d.emit(ir.CreateSequence{Sequence: sequence.Name, SequenceDef: sequence.Canonical()})
}

// dropSequence emits a sequence this schema holds and the target does not, recording how it counted.
func (d *differ) dropSequence(sequence schema.Sequence) {
	if marked := markedBeyond(sequence.Beyond); marked != "" {
		d.refuse(ir.KindDropSequence, sequence.Name, marked)

		return
	}

	d.emit(ir.DropSequence{Sequence: sequence.Name, From: new(sequence.Canonical())})
}

// alterSequence emits a sequence the target schema counts differently, restating it whole rather than dropping the value it reached.
func (d *differ) alterSequence(before, after schema.Sequence) {
	for _, held := range []schema.Sequence{before, after} {
		if marked := markedBeyond(held.Beyond); marked != "" {
			d.refuse(ir.KindAlterSequence, after.Name, marked)

			return
		}
	}

	d.emit(ir.AlterSequence{Sequence: after.Name, Set: after.Canonical(),
		From: new(before.Canonical())})
}
