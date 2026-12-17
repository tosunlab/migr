package ir

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAnAlterSequenceThatChangesNothingIsRefused(t *testing.T) {
	op := AlterSequence{Sequence: "s", Set: SequenceDef{Start: new(int64(1)), Cache: new(int64(1))},
		From: &SequenceDef{}}

	if err := op.Validate(); err == nil || !strings.Contains(err.Error(), "nothing to alter") {
		t.Fatalf("Validate() = %v, want a set that states the recorded defaults refused", err)
	}
}

func TestASequenceIntegerHasOneSpelling(t *testing.T) {
	refused := map[string]string{
		"a JSON number":    `{"op":"create_sequence","sequence":"s","start":1000}`,
		"a leading zero":   `{"op":"create_sequence","sequence":"s","start":"007"}`,
		"a plus sign":      `{"op":"create_sequence","sequence":"s","start":"+7"}`,
		"negative zero":    `{"op":"create_sequence","sequence":"s","increment":"-1","max":"-0","start":"-5"}`,
		"in set":           `{"op":"alter_sequence","sequence":"s","set":{"cache":"010"}}`,
		"in from":          `{"op":"drop_sequence","sequence":"s","from":{"min":"01"}}`,
		"past int64":       `{"op":"create_sequence","sequence":"s","max":"9223372036854775808"}`,
		"a capital":        `{"op":"create_sequence","sequence":"s","Start":"01"}`,
		"a capital null":   `{"op":"create_sequence","sequence":"s","Start":null}`,
		"a capital in set": `{"op":"alter_sequence","sequence":"s","set":{"Cache":"0005"}}`,
		"no set":           `{"op":"alter_sequence","sequence":"s","from":{"cache":"5"}}`,
		"a null set":       `{"op":"alter_sequence","sequence":"s","set":null,"from":{"cache":"5"}}`,
	}

	for name, document := range refused {
		t.Run(name, func(t *testing.T) {
			if op, err := UnmarshalOperation([]byte(document)); err == nil {
				t.Fatalf("decoded %#v from an integer spelled a second way", op)
			}
		})
	}

	held := `{"op":"create_sequence","sequence":"s","start":"-9223372036854775808","increment":"-1",` +
		`"min":"-9223372036854775808","max":"-1"}`

	op, err := UnmarshalOperation([]byte(held))
	if err != nil {
		t.Fatalf("the one spelling of the lowest int64 was refused: %v", err)
	}

	again, err := json.Marshal(op)
	if err != nil {
		t.Fatalf("encoding it again: %v", err)
	}

	if string(again) != held {
		t.Errorf("it encodes as\n%s\nnot as it was read\n%s", again, held)
	}
}

func TestASequenceDocumentNoEngineCanCreateDoesNotDecode(t *testing.T) {
	documents := map[string]string{
		"create": `{"op":"create_sequence","sequence":"s","increment":0}`,
		"alter":  `{"op":"alter_sequence","sequence":"s","set":{"min":5,"max":2}}`,
		"drop":   `{"op":"drop_sequence","sequence":"s","from":{"cache":0}}`,
	}

	for name, document := range documents {
		t.Run(name, func(t *testing.T) {
			if op, err := UnmarshalOperation([]byte(document)); err == nil {
				t.Fatalf("decoded %#v from a definition no engine can create", op)
			}
		})
	}
}
