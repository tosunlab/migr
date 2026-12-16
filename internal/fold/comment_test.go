package fold_test

import (
	"testing"

	"github.com/tosunlab/migr/internal/fold"
	"github.com/tosunlab/migr/internal/ir"
)

func TestACommentFoldsOntoItsTableAndColumnAndALaterOneWithNoTextRemovesIt(t *testing.T) {
	held, refused := fold.Forward(foldable(t), ir.Operations{
		ir.SetComment{Table: "things", Comment: new("what we sell")},
		ir.SetComment{Table: "things", Column: "code", Comment: new("the SKU")},
	})
	if len(refused) > 0 {
		t.Fatalf("folding two comments refused: %v", refused)
	}

	table, _ := held.Table("things")
	code, _ := table.Column("code")

	if table.Comment != "what we sell" || code.Comment != "the SKU" {
		t.Fatalf("the fold holds table comment %q and column comment %q", table.Comment, code.Comment)
	}

	cleared, _ := fold.Forward(held, ir.Operations{ir.SetComment{Table: "things", Column: "code"}})
	table, _ = cleared.Table("things")
	code, _ = table.Column("code")

	if code.Comment != "" || table.Comment != "what we sell" {
		t.Errorf("removing the column's comment left %q on it and %q on the table", code.Comment, table.Comment)
	}

	before, _ := held.Table("things")
	if kept, _ := before.Column("code"); kept.Comment != "the SKU" {
		t.Errorf("folding onto a schema changed the one it started from: the column now reads %q", kept.Comment)
		t.Log("A fold returns a new schema; the one a caller handed it is that caller's.")
	}
}
