package ir

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/tosunlab/migr/internal/schema"
)

// SequenceDef is how a sequence counts, every absent attribute taking its neutral default.
type SequenceDef = schema.SequenceDef

// errSameSequence marks an alter_sequence that states the definition it records, which changes nothing.
var errSameSequence = errors.New(`"set" counts exactly as "from" does, so there is nothing to alter`)

// CreateSequence creates a stand-alone sequence, an attribute left out taking its neutral default.
type CreateSequence struct {
	Sequence string `json:"sequence"`
	SequenceDef
}

// Kind returns the operation's discriminator.
func (o CreateSequence) Kind() Kind { return KindCreateSequence }

// Destructive reports whether the operation can lose data.
func (o CreateSequence) Destructive() bool { return false }

// Reverse drops the sequence, recording how it counted so that drop is reversible in turn.
func (o CreateSequence) Reverse() (Operation, error) {
	return DropSequence{Sequence: o.Sequence, From: new(o.SequenceDef)}, nil
}

func (o CreateSequence) isOperation() {}

// MarshalJSON renders the operation with its discriminator first.
func (o CreateSequence) MarshalJSON() ([]byte, error) {
	type alias CreateSequence

	return marshalOp(KindCreateSequence, alias(o))
}

// Validate reports whether the operation names a sequence that counts in a way an engine can.
func (o CreateSequence) Validate() error {
	if err := requireName("sequence", o.Sequence); err != nil {
		return err
	}

	return o.SequenceDef.Validate()
}

// DropSequence removes a stand-alone sequence, and with it the value it had reached.
type DropSequence struct {
	Sequence string       `json:"sequence"`
	From     *SequenceDef `json:"from,omitempty"`
}

// Kind returns the operation's discriminator.
func (o DropSequence) Kind() Kind { return KindDropSequence }

// Destructive reports whether the operation can lose data.
func (o DropSequence) Destructive() bool { return true }

// Reverse recreates the sequence when how it counted was recorded, starting it over as a dropped table's rows are not restored.
func (o DropSequence) Reverse() (Operation, error) {
	if o.From == nil {
		return nil, missingFrom(KindDropSequence, "sequence definition")
	}

	return CreateSequence{Sequence: o.Sequence, SequenceDef: *o.From}, nil
}

func (o DropSequence) isOperation() {}

// MarshalJSON renders the operation with its discriminator first.
func (o DropSequence) MarshalJSON() ([]byte, error) {
	type alias DropSequence

	return marshalOp(KindDropSequence, alias(o))
}

// Validate reports whether the operation names a sequence and records a usable definition, if any.
func (o DropSequence) Validate() error {
	if err := requireName("sequence", o.Sequence); err != nil {
		return err
	}

	if o.From == nil {
		return nil
	}

	return o.From.Validate()
}

// AlterSequence restates how a sequence counts, leaving the value it has reached where it is.
type AlterSequence struct {
	Sequence string       `json:"sequence"`
	Set      SequenceDef  `json:"set"`
	From     *SequenceDef `json:"from,omitempty"`
}

// Kind returns the operation's discriminator.
func (o AlterSequence) Kind() Kind { return KindAlterSequence }

// Destructive reports whether the operation can lose data.
func (o AlterSequence) Destructive() bool { return false }

// Reverse restores the recorded prior definition.
func (o AlterSequence) Reverse() (Operation, error) {
	if o.From == nil {
		return nil, missingFrom(KindAlterSequence, "previous sequence definition")
	}

	return AlterSequence{Sequence: o.Sequence, Set: *o.From, From: new(o.Set)}, nil
}

func (o AlterSequence) isOperation() {}

// MarshalJSON renders the operation with its discriminator first.
func (o AlterSequence) MarshalJSON() ([]byte, error) {
	type alias AlterSequence

	return marshalOp(KindAlterSequence, alias(o))
}

// Validate reports whether the operation names a sequence and states a usable definition it does not already have.
func (o AlterSequence) Validate() error {
	if err := requireName("sequence", o.Sequence); err != nil {
		return err
	}

	if err := o.Set.Validate(); err != nil {
		return err
	}

	if o.From == nil {
		return nil
	}

	if err := o.From.Validate(); err != nil {
		return err
	}

	if o.Set.Equal(*o.From) {
		return errSameSequence
	}

	return nil
}

// counts are a definition's integer attributes, in the order a refusal names them.
var counts = []string{"start", "increment", "min", "max", "cache"}

// spelledOnce refuses an integer attribute written any way but the one decimal string its value encodes as, so one definition has one spelling.
func spelledOnce(object json.RawMessage) error {
	if len(object) == 0 {
		return nil
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(object, &fields); err != nil {
		return fmt.Errorf("reading the definition: %w", err)
	}

	for _, key := range slices.Sorted(maps.Keys(fields)) {
		if key != strings.ToLower(key) {
			return fmt.Errorf("%q is not a member; every member is spelled in lower case", key)
		}
	}

	for _, name := range counts {
		raw, held := fields[name]
		if !held {
			continue
		}

		var spelled string
		if err := json.Unmarshal(raw, &spelled); err != nil {
			return fmt.Errorf("%q is %s; it is an integer written as a JSON string", name, raw)
		}

		value, err := strconv.ParseInt(spelled, 10, 64)
		if err != nil || strconv.FormatInt(value, 10) != spelled {
			return fmt.Errorf(`%q is %q; it is written as the decimal string of an int64, with no `+
				`sign but a leading "-" and no leading zero`, name, spelled)
		}
	}

	return nil
}

// errNoSet marks an alter_sequence stating no definition, which would otherwise read as one at every default.
var errNoSet = errors.New(`"set" is required: it is the whole definition the sequence ends with, ` +
	`as {} for every attribute at its default`)

// sequenceParts are the objects of a sequence operation's document that hold a definition: itself, "set" and "from".
type sequenceParts struct {
	Set  json.RawMessage `json:"set"`
	From json.RawMessage `json:"from"`
}

// decodeSequenceOp reads a sequence operation, holding every integer it carries to its one spelling and an alter to its set.
func decodeSequenceOp[T Operation](data []byte) (Operation, error) {
	var parts sequenceParts
	if err := json.Unmarshal(data, &parts); err != nil {
		return nil, fmt.Errorf("reading the operation: %w", err)
	}

	if _, alter := any(*new(T)).(AlterSequence); alter && (len(parts.Set) == 0 || string(parts.Set) == "null") {
		return nil, errNoSet
	}

	for _, part := range []json.RawMessage{data, parts.Set, parts.From} {
		if err := spelledOnce(part); err != nil {
			return nil, err
		}
	}

	return decodeOp[T](data)
}

// compile-time proof that every sequence operation satisfies the sealed interface.
var (
	_ Operation = CreateSequence{}
	_ Operation = DropSequence{}
	_ Operation = AlterSequence{}
)
