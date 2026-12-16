package diff

import (
	"reflect"
	"testing"

	"github.com/tosunlab/migr/internal/ir"
)

func TestAChangedCommentIsSetLastRecordingWhatItReplaces(t *testing.T) {
	ops, refused := Diff(commentedUsers(t, "people", "old memo"),
		commentedUsers(t, "", "free text"), Renames{})
	if len(refused) > 0 {
		t.Fatalf("Diff refused: %v", refused)
	}

	want := ir.Operations{
		ir.SetComment{Table: "users", From: &ir.CommentDef{Comment: new("people")}},
		ir.SetComment{Table: "users", Column: "note", Comment: new("free text"),
			From: &ir.CommentDef{Comment: new("old memo")}},
	}
	if !reflect.DeepEqual(ops, want) {
		t.Errorf("Diff returned %v, want %v", ops, want)
	}
}

func TestACommentedTableArrivesAsOneCreateCarryingItsCommentsAndLeavesRecordingThem(t *testing.T) {
	ops, _ := Diff(empty(), commentedUsers(t, "people", "free text"), Renames{})

	created, ok := ops[0].(ir.CreateTable)
	if len(ops) != 1 || !ok || created.Comment == nil || *created.Comment != "people" {
		t.Fatalf("Diff returned %v, want one create_table carrying the table's comment", ops)
	}

	if note := created.Columns[2]; note.Name != "note" || note.Comment == nil || *note.Comment != "free text" {
		t.Errorf("the created note column is %+v, want its comment inline", note)
	}

	gone, _ := Diff(commentedUsers(t, "people", "free text"), empty(), Renames{})

	dropped, ok := gone[len(gone)-1].(ir.DropTable)
	if !ok || dropped.From == nil || dropped.From.Comment == nil || *dropped.From.Comment != "people" {
		t.Log("A drop that does not record a comment rebuilds the table without it on the way back.")
		t.Fatalf("Diff returned %v, want a drop_table recording the table's comment", gone)
	}
}

func TestACommentOnARenamedColumnNamesTheNewName(t *testing.T) {
	for _, one := range comparisons(t) {
		if one.name != "a comment on a column renamed with it" {
			continue
		}

		ops, _ := Diff(one.from, one.to, one.confirmed)

		last, ok := ops[len(ops)-1].(ir.SetComment)
		if !ok || last.Column != "memo" || ops[0].Kind() != ir.KindRenameColumn {
			t.Errorf("Diff returned %v, want the rename first and the comment last, naming memo", ops)
		}
	}
}
