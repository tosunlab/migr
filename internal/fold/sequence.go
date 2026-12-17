package fold

import (
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// heldBySequence is the refusal for a table or view claiming a name a stand-alone sequence holds.
const heldBySequence = "this schema already holds a sequence of that name, and a sequence shares the " +
	"namespace tables and views live in"

// createSequence folds a new stand-alone sequence onto the schema, whose namespace it shares.
func (f *folder) createSequence(at int32, op ir.CreateSequence) {
	if _, taken := f.held.Sequence(op.Sequence); taken {
		f.refuse(at, op.Kind(), op.Sequence, "this schema already holds a sequence of that name")

		return
	}

	if _, taken := f.held.Table(op.Sequence); taken {
		f.refuse(at, op.Kind(), op.Sequence, "this schema already holds a table of that name")

		return
	}

	if _, taken := f.held.View(op.Sequence); taken {
		f.refuse(at, op.Kind(), op.Sequence, "this schema already holds a view of that name")

		return
	}

	f.held.Sequences = append(f.held.Sequences, schema.Sequence{Name: op.Sequence,
		SequenceDef: op.SequenceDef})
}

// dropSequence folds a sequence away.
func (f *folder) dropSequence(at int32, op ir.DropSequence) {
	if _, held := f.held.Sequence(op.Sequence); !held {
		f.refuse(at, op.Kind(), op.Sequence, "this schema holds no such sequence")

		return
	}

	kept := make([]schema.Sequence, 0, len(f.held.Sequences))

	for _, one := range f.held.Sequences {
		if one.Name != op.Sequence {
			kept = append(kept, one)
		}
	}

	f.held.Sequences = kept
}

// alterSequence folds a sequence's restated definition onto it.
func (f *folder) alterSequence(at int32, op ir.AlterSequence) {
	if _, held := f.held.Sequence(op.Sequence); !held {
		f.refuse(at, op.Kind(), op.Sequence, "this schema holds no such sequence")

		return
	}

	f.held.Sequences = mapped(f.held.Sequences, func(one schema.Sequence) schema.Sequence {
		if one.Name == op.Sequence {
			one.SequenceDef = op.Set
		}

		return one
	})
}

// sequenceHolds reports, refusing the operation, a table or view claiming a name a sequence holds.
func (f *folder) sequenceHolds(at int32, kind ir.Kind, name string) bool {
	if _, taken := f.held.Sequence(name); !taken {
		return false
	}

	f.refuse(at, kind, name, heldBySequence)

	return true
}
