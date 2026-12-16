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

func TestACommentedTableIsCreatedAndThenCommented(t *testing.T) {
	ops, _ := Diff(empty(), commentedUsers(t, "people", "free text"), Renames{})
	if len(ops) < 3 || ops[0].Kind() != ir.KindCreateTable {
		t.Fatalf("Diff returned %v, want the table created first", ops)
	}

	last := ops[len(ops)-2:]
	for _, op := range last {
		comment, ok := op.(ir.SetComment)
		if !ok || comment.From == nil || comment.From.Comment != nil {
			t.Errorf("the last operations are %v, want the two comments, each recording there was none", last)
			t.Log("Recorded as none, a rollback removes them; unrecorded, it could not be derived at all.")
		}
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
