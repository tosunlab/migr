package ir

import (
	"strings"
	"testing"
)

func TestAnIdentityNumbersAWholeNumberColumnThatAlwaysHoldsAValueAndNothingElseFillsIt(t *testing.T) {
	id := func(spelling string) Column {
		return Column{Name: "id", Type: mustType(t, spelling), Identity: IdentityByDefault}
	}

	nullable, defaulted, generated, unknown := id("int64"), id("int64"), id("int64"), id("int64")
	nullable.Nullable = true
	defaulted.Default = Literal("1")
	generated.Generated = &Generated{Expression: "1", Storage: StorageStored}
	unknown.Identity = "sometimes"

	always := id("int16")
	always.Identity = IdentityAlways

	cases := map[string]struct {
		column Column
		want   string
	}{
		"int16 always":     {column: always},
		"int32 by default": {column: id("int32")},
		"int64 by default": {column: id("int64")},
		"a decimal":        {column: id("decimal(10,0)"), want: "int16, int32 or int64"},
		"a uuid":           {column: id("uuid"), want: "int16, int32 or int64"},
		"nullable":         {column: nullable, want: "cannot be nullable"},
		"defaulted":        {column: defaulted, want: "takes no default"},
		"generated":        {column: generated, want: "not both"},
		"an unknown kind":  {column: unknown, want: `"sometimes"`},
	}

	for name, c := range cases {
		err := c.column.Validate()

		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: refused a well-formed identity: %v", name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: validated as %v, want a refusal naming %q", name, err, c.want)
		}
	}
}

func TestAnIdentityRaisesItsOperationToIRVersionFourAndRoundTripsAsAString(t *testing.T) {
	id := Column{Name: "id", Type: mustType(t, "int64"), Identity: IdentityAlways}

	for name, op := range map[string]Operation{
		"create_table": CreateTable{Table: "t", Columns: []Column{id}, PrimaryKey: []string{"id"}},
		"add_column":   AddColumn{Table: "t", Column: id},
		"drop_column":  DropColumn{Table: "t", Column: "id", From: &id},
		"drop_table":   DropTable{Table: "t", From: &TableDef{Columns: []Column{id}}},
	} {
		if got := Since(op); got != 4 {
			t.Errorf("%s carrying an identity column is carried from irVersion %d, want 4", name, got)
		}
	}

	if got := sinceWhat(AddColumn{Table: "t", Column: id}); got != "add_column carrying an identity column" {
		t.Errorf("the version is explained as %q", got)
	}

	encoded, err := Marshal(id)
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(string(encoded), `"identity":"always"`) {
		t.Errorf("an identity column encodes as %s", encoded)
	}

	var decoded Column
	if err := Unmarshal(encoded, &decoded); err != nil || decoded.Identity != IdentityAlways {
		t.Errorf("decoding %s gave %+v, %v", encoded, decoded, err)
	}

	plain, _ := Marshal(Column{Name: "n", Type: mustType(t, "int64")})
	if strings.Contains(string(plain), "identity") {
		t.Errorf("a column that numbers nothing encodes an identity: %s", plain)
	}
}

func TestAnAlterationThatWouldLeaveAnIdentitySomethingNoIdentityCanBeIsNamed(t *testing.T) {
	bigger := mustType(t, "int64")
	text := mustType(t, "text")

	cases := map[string]struct {
		op   AlterColumn
		want string
	}{
		"a widening":       {op: AlterColumn{Type: &bigger}},
		"a tightening":     {op: AlterColumn{Nullable: new(false)}},
		"made nullable":    {op: AlterColumn{Nullable: new(true)}, want: "nullable"},
		"given a default":  {op: AlterColumn{Default: Literal("1")}, want: "default"},
		"retyped to text":  {op: AlterColumn{Type: &text}, want: "cannot become text"},
		"its default gone": {op: AlterColumn{DropDefault: true}},
	}

	for name, c := range cases {
		got := UnfitForIdentity(c.op)
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: named %q, want %q", name, got, c.want)
		}
	}
}
