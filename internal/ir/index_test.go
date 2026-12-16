package ir

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAnIndexHasOneSpellingAndRefusesTheOthers(t *testing.T) {
	cases := map[string]struct {
		op   AddIndex
		want string
	}{
		"plain columns":         {op: AddIndex{Table: "t", Name: "i", Columns: []string{"a"}}},
		"partial":               {op: AddIndex{Table: "t", Name: "i", Columns: []string{"a"}, Where: "a > 0"}},
		"expression":            {op: AddIndex{Table: "t", Name: "i", Keys: []IndexKey{{Column: "a"}, {Expression: "lower(b)"}}}},
		"unique partial":        {op: AddIndex{Table: "t", Name: "i", Columns: []string{"a"}, Where: "a > 0", Unique: true}},
		"unique expression":     {op: AddIndex{Table: "t", Name: "i", Keys: []IndexKey{{Expression: "lower(b)"}}, Unique: true}},
		"both spellings":        {op: AddIndex{Table: "t", Name: "i", Columns: []string{"a"}, Keys: []IndexKey{{Expression: "x"}}}, want: "not both"},
		"keys of columns alone": {op: AddIndex{Table: "t", Name: "i", Keys: []IndexKey{{Column: "a"}}}, want: "what columns says"},
		"a part that is both":   {op: AddIndex{Table: "t", Name: "i", Keys: []IndexKey{{Column: "a", Expression: "x"}}}, want: "exactly one"},
		"a blank predicate":     {op: AddIndex{Table: "t", Name: "i", Columns: []string{"a"}, Where: "  "}, want: "blank"},
		"a plain unique index":  {op: AddIndex{Table: "t", Name: "i", Columns: []string{"a"}, Unique: true}, want: "add_unique"},
		"no key at all":         {op: AddIndex{Table: "t", Name: "i"}, want: "columns"},
	}

	for name, c := range cases {
		err := c.op.Validate()

		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: refused a well-formed index: %v", name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: validated as %v, want a refusal saying %q", name, err, c.want)
		}
	}
}

func TestAnIndexUsingWhatVersionFourAddedNeedsItAndAPlainOneKeepsItsBytes(t *testing.T) {
	plain := AddIndex{Table: "users", Name: "i", Columns: []string{"email"}}
	if got := Since(plain); got != 1 {
		t.Errorf("a plain add_index is carried from irVersion %d, want 1", got)
	}

	encoded, err := json.Marshal(plain)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	if want := `{"op":"add_index","table":"users","name":"i","columns":["email"]}`; string(encoded) != want {
		t.Log("A version-1 document's checksum covers these bytes; a new omitted field must leave them alone.")
		t.Errorf("a plain add_index encodes as %s, want %s", encoded, want)
	}

	partial := plain
	partial.Where = "email IS NOT NULL"

	for name, op := range map[string]Operation{
		"partial add_index":   partial,
		"recorded drop_index": DropIndex{Table: "users", Name: "i", From: &IndexDef{Columns: []string{"email"}, Where: "x"}},
		"unique expression":   AddIndex{Table: "users", Name: "i", Keys: []IndexKey{{Expression: "lower(email)"}}, Unique: true},
	} {
		if got := Since(op); got != 4 {
			t.Errorf("%s is carried from irVersion %d, want 4", name, got)
		}
	}

	if got := sinceWhat(partial); got != "add_index carrying keys, where or unique" {
		t.Errorf("a partial index's version is explained as %q", got)
	}
}

func TestAReversedIndexDropRebuildsEverythingItRecorded(t *testing.T) {
	recorded := IndexDef{Keys: []IndexKey{{Column: "tenant"}, {Expression: "lower(email)"}},
		Where: "deleted_at IS NULL", Unique: true}

	back, err := DropIndex{Table: "users", Name: "i", From: &recorded}.Reverse()
	if err != nil {
		t.Fatalf("Reverse: %v", err)
	}

	added, ok := back.(AddIndex)
	if !ok || added.Def().Where != recorded.Where || !added.Unique || len(added.Keys) != 2 {
		t.Errorf("reversing a recorded drop_index gave %+v, want every recorded field back", back)
	}

	decoded, err := UnmarshalOperation(mustJSON(t, DropIndex{Table: "users", Name: "i", From: &recorded}))
	if err != nil {
		t.Fatalf("decoding a recorded drop_index: %v", err)
	}

	if got := decoded.(DropIndex).From; got == nil || got.Where != recorded.Where || len(got.Keys) != 2 {
		t.Errorf("a recorded drop_index decoded as %+v", got)
	}
}

func mustJSON(t *testing.T, op Operation) []byte {
	t.Helper()

	encoded, err := json.Marshal(op)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	return encoded
}

func TestAnIndexUsingEngineTextRecordsItselfInItsInverseAndAPlainOneDoesNot(t *testing.T) {
	plain, _ := AddIndex{Table: "t", Name: "i", Columns: []string{"a"}}.Reverse()
	if plain.(DropIndex).From != nil {
		t.Errorf("a plain index's inverse records %+v, want nothing, as every existing derived down has", plain)
	}

	partial, _ := AddIndex{Table: "t", Name: "i", Columns: []string{"a"}, Where: "a > 0", Unique: true}.Reverse()
	if from := partial.(DropIndex).From; from == nil || from.Where != "a > 0" || !from.Unique {
		t.Errorf("a partial unique index's inverse records %+v, want its definition", from)
		t.Log("Without it the derived drop cannot be ordered as what it removes, nor reversed.")
	}
}

func TestAKeyPartCarryingBothAColumnAndAnExpressionIsRefusedEvenWhenTheColumnIsBlank(t *testing.T) {
	op := AddIndex{Table: "t", Name: "i", Keys: []IndexKey{{Column: " ", Expression: "lower(email)"}}}
	if err := op.Validate(); err == nil {
		t.Error("a part naming a blank column and an expression validated")
		t.Log("PostgreSQL and SQLite would compile the column and MySQL the expression: one payload, two indexes.")
	}
}
