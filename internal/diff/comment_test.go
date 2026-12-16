package diff

import (
	"reflect"
	"testing"

	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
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

func TestAShapedIndexIsAddedWithEveryFieldAndDroppedRecordingThem(t *testing.T) {
	ops, refused := Diff(users(t), shapedUsers(t, "note IS NOT NULL"), Renames{})
	if len(refused) != 0 {
		t.Fatalf("Diff refused %v", refused)
	}

	var partial, expression ir.AddIndex

	for _, op := range ops {
		if added, ok := op.(ir.AddIndex); ok && added.Name == "uq_users_live_email" {
			partial = added
		} else if ok && added.Name == "idx_users_id_note" {
			expression = added
		}
	}

	if partial.Where != "note IS NOT NULL" || len(partial.Columns) != 1 {
		t.Errorf("the partial unique index was emitted as %+v", partial)
	}

	if len(expression.Keys) != 2 || expression.Keys[1].Expression != "lower(note)" || len(expression.Columns) != 0 {
		t.Errorf("the expression index was emitted as %+v, want its keys in order and no columns", expression)
	}

	gone, _ := Diff(shapedUsers(t, "note IS NOT NULL"), users(t), Renames{})
	for _, op := range gone {
		dropped, ok := op.(ir.DropIndex)
		if !ok || dropped.From == nil || (dropped.From.Where == "" && len(dropped.From.Keys) == 0) {
			t.Errorf("Diff emitted %+v going back, want each drop recording its shape", op)
		}
	}
}

func TestAPlainUniqueIndexIsStillAConstraintsToSay(t *testing.T) {
	plain := changed(users(t), "users", func(table schema.Table) schema.Table {
		table.Indexes = []schema.Index{{Name: "uq", Columns: []string{"email"}, Unique: true}}

		return table
	})

	if _, refused := Diff(users(t), plain, Renames{}); len(refused) != 1 {
		t.Errorf("a plain unique index was refused %d times, want once", len(refused))
		t.Log("add_index refuses unique without keys or where, so emitting it would produce an invalid operation.")
	}
}

func TestRenamingAColumnAnExpressionIndexOnlyKeysOnIsTheRenameAlone(t *testing.T) {
	for _, one := range comparisons(t) {
		if one.name != "a key column renamed under an expression index" {
			continue
		}

		ops, _ := Diff(one.from, one.to, one.confirmed)
		if len(ops) != 1 || ops[0].Kind() != ir.KindRenameColumn {
			t.Errorf("Diff proposed %v, want the rename alone", kindsOf(ops))
			t.Log("The index's key part follows the rename; rebuilding it would hold a lock for nothing.")
		}
	}
}

func TestADroppedIndexAboveARenameRecordsItsColumnsUnderTheirOldNames(t *testing.T) {
	for _, one := range comparisons(t) {
		if one.name != "a column the predicate and expression spell, renamed" {
			continue
		}

		ops, _ := Diff(one.from, one.to, one.confirmed)
		for _, op := range ops {
			if dropped, ok := op.(ir.DropIndex); ok && dropped.Name == "idx_users_live_note" {
				if len(dropped.From.Columns) != 1 || dropped.From.Columns[0] != "note" {
					t.Errorf("the drop above the rename records %v, want the column's old name", dropped.From.Columns)
				}
			}
		}
	}
}
