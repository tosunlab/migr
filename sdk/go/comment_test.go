package migr

import (
	"strings"
	"testing"

	"github.com/tosunlab/migr/sdk/go/internal/wire"
)

func TestAnInlineCommentRaisesTheVersionToFour(t *testing.T) {
	plain := CreateTable{Table: "t", Columns: []Column{{Name: "c", Type: Text()}}}
	if got := since(plain); got != 1 {
		t.Errorf("a create_table with no comment needs irVersion %d, want 1", got)
	}

	commented := []Operation{
		CreateTable{Table: "t", Columns: []Column{{Name: "c", Type: Text()}},
			Comment: pointerTo("who they are")},
		CreateTable{Table: "t", Columns: []Column{{Name: "c", Type: Text(),
			Comment: pointerTo("their name")}}},
		AddColumn{Table: "t", Column: Column{Name: "c", Type: Text(),
			Comment: pointerTo("added later")}},
		DropTable{Table: "t", From: &TableDef{Columns: []Column{{Name: "c", Type: Text()}},
			Comment: pointerTo("what it was")}},
		DropColumn{Table: "t", Column: "c",
			From: &Column{Name: "c", Type: Text(), Comment: pointerTo("what it was")}},
	}

	for _, op := range commented {
		if got := since(op); got != 4 {
			t.Errorf("a %s carrying a comment needs irVersion %d, want 4", op.Kind(), got)
		}
	}

	if wire.IRVersion < 4 {
		t.Errorf("this SDK emits comments and states it emits up to irVersion %d", wire.IRVersion)
	}
}

func TestTheBuilderGivesANewTableAndItsColumnsACommentInline(t *testing.T) {
	built := newSchema(nil, version, Up, ModeApply)
	chained := built.CreateTable("users").
		Commented("everyone who can sign in").
		Column("id", UUID()).
		Column("email", String(255)).Commented("where receipts go").
		PrimaryKey("id").build.ops[0]

	want := CreateTable{
		Table: "users",
		Columns: []Column{
			{Name: "id", Type: UUID()},
			{Name: "email", Type: String(255), Comment: pointerTo("where receipts go")},
		},
		PrimaryKey: []string{"id"},
		Comment:    pointerTo("everyone who can sign in"),
	}

	assertSameBytes(t, chained, want)
}

func TestTheBuilderGivesAnAddedColumnACommentInline(t *testing.T) {
	built := newSchema(nil, version, Up, ModeApply)
	chained := built.Table("users").
		AddColumn("plan", String(32)).Null().Commented("the tier").build.ops[0]

	want := AddColumn{Table: "users",
		Column: Column{Name: "plan", Type: String(32), Nullable: true, Comment: pointerTo("the tier")}}

	assertSameBytes(t, chained, want)
}

func TestAnEmptyInlineCommentIsRefused(t *testing.T) {
	refused := []Operation{
		CreateTable{Table: "t", Columns: []Column{{Name: "c", Type: Text()}},
			Comment: pointerTo("")},
		CreateTable{Table: "t", Columns: []Column{{Name: "c", Type: Text(),
			Comment: pointerTo("")}}},
		AddColumn{Table: "t", Column: Column{Name: "c", Type: Text(), Comment: pointerTo("")}},
		DropTable{Table: "t", From: &TableDef{Columns: []Column{{Name: "c", Type: Text()}},
			Comment: pointerTo("")}},
	}

	for _, op := range refused {
		if _, err := documentsOf([]Operation{op}); err == nil {
			t.Errorf("a %s carrying an empty comment was sent", op.Kind())
		} else if !strings.Contains(err.Error(), "is empty") {
			t.Errorf("the refusal of a %s does not say the comment is empty: %v", op.Kind(), err)
		}
	}
}

// assertSameBytes reports whether a built operation and a hand-constructed one emit the same bytes.
func assertSameBytes(t *testing.T, built Operation, want Operation) {
	t.Helper()

	got, err := documentOf(built)
	if err != nil {
		t.Fatalf("the chain built an operation this SDK refuses: %v", err)
	}

	expected, err := documentOf(want)
	if err != nil {
		t.Fatalf("the hand-constructed operation is refused: %v", err)
	}

	if string(got) != string(expected) {
		t.Errorf("the builder and the hand-constructed operation differ\nchain %s\n hand %s",
			got, expected)
	}
}
