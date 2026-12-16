package ir

import (
	"errors"
	"testing"
)

func TestAnEmptyCommentIsRefusedSinceEveryEngineReadsItAsNone(t *testing.T) {
	for name, op := range map[string]SetComment{
		"new":   {Table: "users", Comment: new("")},
		"prior": {Table: "users", From: &CommentDef{Comment: new("")}},
	} {
		if err := op.Validate(); !errors.Is(err, errEmptyComment) {
			t.Errorf("an empty %s comment validated as %v, want errEmptyComment", name, err)
			t.Log("Two spellings of no comment would make one schema diff against itself.")
		}
	}
}

func TestSetCommentIsCarriedFromIRVersionFour(t *testing.T) {
	if got := Since(SetComment{Table: "users"}); got != 4 {
		t.Errorf("set_comment is carried from irVersion %d, want 4", got)
	}
}

func TestACommentCarriedInlineRaisesItsOperationToIRVersionFourAndRoundTripsThroughADrop(t *testing.T) {
	column := Column{Name: "email", Type: mustType(t, "text"), Comment: new("where receipts go")}

	for name, op := range map[string]Operation{
		"create_table": CreateTable{Table: "users", Columns: []Column{column}},
		"commented create_table": CreateTable{Table: "users", Columns: []Column{{Name: "id",
			Type: mustType(t, "int64")}}, Comment: new("people")},
		"add_column":  AddColumn{Table: "users", Column: column},
		"drop_column": DropColumn{Table: "users", Column: "email", From: &column},
		"drop_table":  DropTable{Table: "users", From: &TableDef{Columns: []Column{column}}},
	} {
		if got := Since(op); got != 4 {
			t.Errorf("%s carrying a comment is carried from irVersion %d, want 4", name, got)
		}
	}

	if got := Since(AddColumn{Table: "users", Column: Column{Name: "x", Type: mustType(t, "text")}}); got != 1 {
		t.Errorf("an add_column with no comment is carried from irVersion %d, want 1", got)
		t.Log("A version-1 document keeps its exact bytes, which a comment it does not hold must not change.")
	}

	dropped := DropTable{Table: "users", From: &TableDef{Columns: []Column{column}, Comment: new("people")}}

	back, err := dropped.Reverse()
	if err != nil {
		t.Fatalf("Reverse: %v", err)
	}

	created, ok := back.(CreateTable)
	if !ok || created.Comment == nil || *created.Comment != "people" || created.Columns[0].Comment == nil {
		t.Errorf("reversing a commented drop_table gave %+v, want the table and its column comment back", back)
	}

	for name, op := range map[string]Operation{
		"column":   AddColumn{Table: "users", Column: Column{Name: "x", Type: mustType(t, "text"), Comment: new("")}},
		"table":    CreateTable{Table: "users", Columns: []Column{column}, Comment: new("")},
		"recorded": DropTable{Table: "users", From: &TableDef{Columns: []Column{column}, Comment: new("")}},
	} {
		if err := op.Validate(); !errors.Is(err, errEmptyComment) {
			t.Errorf("an empty %s comment validated as %v, want errEmptyComment", name, err)
		}
	}
}
