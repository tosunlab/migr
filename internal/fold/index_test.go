package fold_test

import (
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/fold"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

func TestAColumnAnIndexSpellsInEngineSQLIsNeitherRenamedNorDroppedByGuessing(t *testing.T) {
	shaped, refused := fold.Forward(foldable(t), ir.Operations{
		ir.AddIndex{Table: "things", Name: "live_code", Columns: []string{"id"}, Where: "loose IS NOT NULL"},
	})
	if len(refused) > 0 {
		t.Fatalf("folding a partial index refused: %v", refused)
	}

	for name, op := range map[string]ir.Operation{
		"rename": ir.RenameColumn{Table: "things", From: "loose", To: "slack"},
		"drop":   ir.DropColumn{Table: "things", Column: "loose"},
	} {
		_, refused := fold.Forward(shaped, ir.Operations{op})
		if len(refused) != 1 || !strings.Contains(refused[0].Describe(), "live_code") {
			t.Errorf("a %s of a column the predicate spells folded as %v, want a refusal naming the index", name, refused)
			t.Log("PostgreSQL rewrites or drops such an index and SQLite refuses the drop; a projection cannot say which.")
		}
	}
}

func TestAnExpressionIndexsColumnPartFollowsARenameItsTextDoesNotSpell(t *testing.T) {
	held, refused := fold.Forward(foldable(t), ir.Operations{
		ir.AddIndex{Table: "things", Name: "by_code", Keys: []ir.IndexKey{{Column: "code"}, {Expression: "lower(loose)"}}},
		ir.RenameColumn{Table: "things", From: "code", To: "sku"},
	})
	if len(refused) > 0 {
		t.Fatalf("renaming a column only a key part names refused: %v", refused)
	}

	table, _ := held.Table("things")
	for _, index := range table.Indexes {
		if index.Name == "by_code" {
			want := []schema.IndexKey{{Column: "sku"}, {Expression: "lower(loose)"}}
			if len(index.Keys) != 2 || index.Keys[0] != want[0] || index.Keys[1] != want[1] {
				t.Errorf("the index's key reads %v after the rename, want %v", index.Keys, want)
			}
		}
	}
}

func TestAProjectionOfAnIndexComparesEqualToTheEnginesOwnSpellingOfIt(t *testing.T) {
	desired, refused := fold.Forward(foldable(t), ir.Operations{
		ir.AddIndex{Table: "things", Name: "by_loose", Keys: []ir.IndexKey{{Column: "id"}, {Expression: "lower(loose)"}},
			Where: "loose IS NOT NULL", Unique: true},
	})
	if len(refused) > 0 {
		t.Fatalf("folding refused: %v", refused)
	}

	live, refused := fold.Forward(foldable(t), ir.Operations{
		ir.AddIndex{Table: "things", Name: "by_loose", Keys: []ir.IndexKey{{Column: "id"}, {Expression: "lower((loose)::text)"}},
			Where: "(loose IS NOT NULL)", Unique: true},
	})
	if len(refused) > 0 || live.Equal(desired) {
		t.Fatalf("the engine's spelling is not a schema of its own to compare against: %v", refused)
	}

	if !fold.Comparable(live, desired).Equal(live) {
		t.Error("an up-to-date database differs from its projection only in how the engine spells the index")
		t.Log("Compared as written, migr diff would propose rebuilding every such index forever.")
	}
}
