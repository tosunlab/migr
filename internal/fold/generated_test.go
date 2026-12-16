package fold_test

import (
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/diff"
	"github.com/tosunlab/migr/internal/fold"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

func TestAGeneratedColumnFoldsComputingAndAColumnItComputesFromIsNotMovedByGuessing(t *testing.T) {
	computed := ir.Column{Name: "code_lower", Type: logical(t, "string(32)"), Nullable: true,
		Generated: &ir.Generated{Expression: "lower(code)", Storage: ir.StorageStored}}

	held, refused := fold.Forward(foldable(t), ir.Operations{ir.AddColumn{Table: "things", Column: computed}})
	if len(refused) > 0 {
		t.Fatalf("folding a generated column refused: %v", refused)
	}

	table, _ := held.Table("things")
	if column, _ := table.Column("code_lower"); column.Generated == nil || !column.Generated.Stored ||
		column.Generated.Expression != "lower(code)" {
		t.Errorf("the generated column folded as %+v", column)
	}

	for name, op := range map[string]ir.Operation{
		"rename": ir.RenameColumn{Table: "things", From: "code", To: "sku"},
		"drop":   ir.DropColumn{Table: "things", Column: "code"},
	} {
		_, refused := fold.Forward(held, ir.Operations{op})
		if len(refused) != 1 || !strings.Contains(refused[0].Describe(), "code_lower") {
			t.Errorf("a %s of a column a generated one computes from folded as %v", name, refused)
		}
	}
}

func TestAProjectionOfAGeneratedColumnComparesEqualToTheEnginesOwnSpellingOfIt(t *testing.T) {
	column := func(expression string) ir.Operations {
		return ir.Operations{ir.AddColumn{Table: "things", Column: ir.Column{Name: "code_lower",
			Type: logical(t, "string(32)"), Nullable: true,
			Generated: &ir.Generated{Expression: expression, Storage: ir.StorageStored}}}}
	}

	desired, _ := fold.Forward(foldable(t), column("lower(code)"))
	live, _ := fold.Forward(foldable(t), column("lower((code)::text)"))

	if !fold.Comparable(live, desired).Equal(live) {
		t.Error("an up-to-date database differs from its projection only in how the engine spells the expression")
	}

	moved := desired.Canonical()
	for i := range moved.Tables {
		for j := range moved.Tables[i].Columns {
			if moved.Tables[i].Columns[j].Generated != nil {
				moved.Tables[i].Columns[j].Generated = &schema.Generated{Expression: "lower(code)"}
			}
		}
	}

	if fold.Comparable(live, moved).Equal(live) {
		t.Error("a column moved from stored to virtual compares equal once the live text is carried across")
	}
}

func TestAConfirmedRenameOfAGeneratedColumnIsTheRenameAloneWhateverTheEngineCallsItsExpression(t *testing.T) {
	column := func(name, expression string) ir.Operations {
		return ir.Operations{ir.AddColumn{Table: "things", Column: ir.Column{Name: name,
			Type: logical(t, "string(32)"), Nullable: true,
			Generated: &ir.Generated{Expression: expression, Storage: ir.StorageStored}}}}
	}

	live, _ := fold.Forward(foldable(t), column("code_lower", "lower((code)::text)"))
	desired, _ := fold.Forward(foldable(t), column("code_lc", "lower(code)"))
	confirmed := diff.Renames{Columns: []diff.ColumnRename{{Table: "things", From: "code_lower", To: "code_lc"}}}

	ops, refused := diff.Diff(live, fold.Comparable(diff.Renamed(live, desired, confirmed), desired), confirmed)
	if len(ops) != 1 || ops[0].Kind() != ir.KindRenameColumn || len(refused) != 0 {
		t.Errorf("renaming a generated column proposed %v and refused %v, want the rename alone", ops, refused)
		t.Log("The live text is carried across by name, so it has to be carried across by the name the rename gives it.")
	}
}
