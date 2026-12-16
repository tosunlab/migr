package ir

import (
	"errors"
	"strings"
	"testing"
)

func TestAGeneratedColumnSaysWhatItComputesAndWhereAndTakesNoDefault(t *testing.T) {
	text := mustType(t, "text")

	cases := map[string]struct {
		column Column
		want   string
	}{
		"stored":        {column: Column{Name: "c", Type: text, Generated: &Generated{Expression: "lower(e)", Storage: StorageStored}}},
		"virtual":       {column: Column{Name: "c", Type: text, Generated: &Generated{Expression: "lower(e)", Storage: StorageVirtual}}},
		"no expression": {column: Column{Name: "c", Type: text, Generated: &Generated{Expression: " ", Storage: StorageStored}}, want: "expression"},
		"no storage":    {column: Column{Name: "c", Type: text, Generated: &Generated{Expression: "lower(e)"}}, want: "storage"},
		"and a default": {column: Column{Name: "c", Type: text, Default: Literal("x"), Generated: &Generated{Expression: "lower(e)", Storage: StorageStored}}, want: "default"},
	}

	for name, c := range cases {
		err := c.column.Validate()

		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: refused a well-formed generated column: %v", name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: validated as %v, want a refusal naming %q", name, err, c.want)
		}
	}

	if err := (Column{Name: "c", Type: text, Default: Literal("x"), Generated: &Generated{Expression: "e", Storage: StorageStored}}).Validate(); !errors.Is(err, errGeneratedDefault) {
		t.Errorf("a defaulted generated column validated as %v, want errGeneratedDefault", err)
	}
}

func TestAGeneratedColumnRaisesItsOperationToIRVersionFour(t *testing.T) {
	generated := Column{Name: "c", Type: mustType(t, "text"), Generated: &Generated{Expression: "lower(e)", Storage: StorageVirtual}}

	for name, op := range map[string]Operation{
		"create_table": CreateTable{Table: "t", Columns: []Column{generated}},
		"add_column":   AddColumn{Table: "t", Column: generated},
		"drop_column":  DropColumn{Table: "t", Column: "c", From: &generated},
		"drop_table":   DropTable{Table: "t", From: &TableDef{Columns: []Column{generated}}},
	} {
		if got := Since(op); got != 4 {
			t.Errorf("%s carrying a generated column is carried from irVersion %d, want 4", name, got)
		}
	}

	if got := sinceWhat(AddColumn{Table: "t", Column: generated}); got != "add_column carrying a generated column" {
		t.Errorf("the version is explained as %q", got)
	}
}
