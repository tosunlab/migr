package migr

import "errors"

// errSameSequence marks an alter_sequence that states the definition it records, which changes nothing.
var errSameSequence = errors.New(`"set" counts exactly as "from" does, so there is nothing to alter`)

// CreateSequence creates a stand-alone sequence, an attribute left out taking its neutral default.
type CreateSequence struct {
	// Sequence is the sequence's own name.
	Sequence string `json:"sequence"`
	SequenceDef
}

// Kind names this operation, which is create_sequence.
func (o CreateSequence) Kind() Kind { return KindCreateSequence }

// MarshalJSON renders the operation with its discriminator first.
func (o CreateSequence) MarshalJSON() ([]byte, error) {
	type alias CreateSequence

	return marshalOp(KindCreateSequence, alias(o))
}

// check reports a sequence created with no name, or counting in a way no engine can.
func (o CreateSequence) check() error {
	if err := requireName("sequence", o.Sequence); err != nil {
		return err
	}

	return o.SequenceDef.check()
}

// DropSequence removes a stand-alone sequence, and with it the value it had reached.
type DropSequence struct {
	// Sequence is the sequence's own name.
	Sequence string `json:"sequence"`
	// From records how it counted, without which the drop cannot be undone.
	From *SequenceDef `json:"from,omitempty"`
}

// Kind names this operation, which is drop_sequence.
func (o DropSequence) Kind() Kind { return KindDropSequence }

// MarshalJSON renders the operation with its discriminator first.
func (o DropSequence) MarshalJSON() ([]byte, error) {
	type alias DropSequence

	return marshalOp(KindDropSequence, alias(o))
}

// check reports a drop that names no sequence, or records a definition no engine can rebuild.
func (o DropSequence) check() error {
	if err := requireName("sequence", o.Sequence); err != nil {
		return err
	}

	if o.From == nil {
		return nil
	}

	return o.From.check()
}

// AlterSequence restates how a sequence counts, leaving the value it has reached where it is.
type AlterSequence struct {
	// Sequence is the sequence's own name.
	Sequence string `json:"sequence"`
	// Set is how the sequence is to count from now on, stated in full.
	Set SequenceDef `json:"set"`
	// From records how it counted before, without which the alter cannot be undone.
	From *SequenceDef `json:"from,omitempty"`
}

// Kind names this operation, which is alter_sequence.
func (o AlterSequence) Kind() Kind { return KindAlterSequence }

// MarshalJSON renders the operation with its discriminator first.
func (o AlterSequence) MarshalJSON() ([]byte, error) {
	type alias AlterSequence

	return marshalOp(KindAlterSequence, alias(o))
}

// check reports an alter naming no sequence, counting in a way no engine can, or changing nothing.
func (o AlterSequence) check() error {
	if err := requireName("sequence", o.Sequence); err != nil {
		return err
	}

	if err := o.Set.check(); err != nil {
		return err
	}

	if o.From == nil {
		return nil
	}

	if err := o.From.check(); err != nil {
		return err
	}

	if o.Set.equal(*o.From) {
		return errSameSequence
	}

	return nil
}
