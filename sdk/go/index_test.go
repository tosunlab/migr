package migr

import (
	"errors"
	"strings"
	"testing"

	"github.com/tosunlab/migr/sdk/go/internal/wire"
)

func TestABlankWherePredicateIsRefusedAtApply(t *testing.T) {
	s := newSchema(counting{}, version, Up, ModeApply)

	err := s.Table("users").AddIndex("idx_users_live", "email").Where("  ").Apply(t.Context())
	if err == nil {
		t.Fatal("an index with a blank where predicate was emitted as a full index")
	}

	if !errors.Is(err, ErrInvalidOperation) {
		t.Errorf("the failure is not an invalid operation: %v", err)
	}

	for _, want := range []string{"add_index", "blank"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the failure does not name %q: %v", want, err)
		}
	}
}

func TestAnExtendedIndexRaisesTheVersionToFour(t *testing.T) {
	plain := AddIndex{Table: "t", Name: "i", Columns: []string{"c"}}
	if got := since(plain); got != 1 {
		t.Errorf("an index over plain columns needs irVersion %d, want 1", got)
	}

	extended := []Operation{
		AddIndex{Table: "t", Name: "i", Columns: []string{"c"}, Where: "deleted_at IS NULL"},
		AddIndex{Table: "t", Name: "i", Keys: []IndexKey{Expr("lower(c)")}},
		AddIndex{Table: "t", Name: "i", Columns: []string{"c"}, Where: "a > 0", Unique: true},
		DropIndex{Table: "t", Name: "i", From: &IndexDef{Keys: []IndexKey{Expr("lower(c)")}}},
	}

	for _, op := range extended {
		if got := since(op); got != 4 {
			t.Errorf("an extended %s needs irVersion %d, want 4", op.Kind(), got)
		}
	}

	if wire.IRVersion < 4 {
		t.Errorf("this SDK emits extended indexes and states it emits up to irVersion %d", wire.IRVersion)
	}
}

func TestTheBuilderBuildsAPartialUniqueIndex(t *testing.T) {
	built := newSchema(nil, version, Up, ModeApply).
		Table("users").
		AddIndex("uq_users_live_email", "email").Where("deleted_at IS NULL").Unique().build.ops[0]

	want := AddIndex{Table: "users", Name: "uq_users_live_email", Columns: []string{"email"},
		Where: "deleted_at IS NULL", Unique: true}

	assertSameBytes(t, built, want)
}

func TestTheBuilderBuildsAnExpressionIndex(t *testing.T) {
	built := newSchema(nil, version, Up, ModeApply).
		Table("users").
		AddIndexOn("idx_users_lower_email", Key("tenant_id"), Expr("lower(email)")).build.ops[0]

	want := AddIndex{Table: "users", Name: "idx_users_lower_email",
		Keys: []IndexKey{{Column: "tenant_id"}, {Expression: "lower(email)"}}}

	assertSameBytes(t, built, want)
}

func TestAKeyOfOnlyColumnsIsSpelledColumns(t *testing.T) {
	built := newSchema(nil, version, Up, ModeApply).
		Table("users").
		AddIndexOn("idx_users_email", Key("tenant_id"), Key("email")).build.ops[0]

	document, err := documentOf(built)
	if err != nil {
		t.Fatalf("the chain built an index this SDK refuses: %v", err)
	}

	got := string(document)
	if strings.Contains(got, "keys") {
		t.Errorf("a key of only columns was spelled keys: %s", got)
	}

	if !strings.Contains(got, `"columns":["tenant_id","email"]`) {
		t.Errorf("a key of only columns was not spelled columns: %s", got)
	}
}

func TestDropIndexStillAcceptsTheColumnsSpellingOlderMigrationsWrote(t *testing.T) {
	old := newSchema(nil, version, Up, ModeApply).
		Table("users").DropIndex("idx_users_email").Was(Columns("email")).build.ops[0]

	document, err := documentOf(old)
	if err != nil {
		t.Fatalf("the old Columns spelling no longer builds: %v", err)
	}

	want := `{"op":"drop_index","table":"users","name":"idx_users_email","from":{"columns":["email"]}}`
	if string(document) != want {
		t.Errorf("the old spelling does not emit what it did\n got %s\nwant %s", document, want)
	}

	def := newSchema(nil, version, Up, ModeApply).
		Table("users").DropIndex("idx_users_email").
		Was(IndexDef{Columns: []string{"email"}}).build.ops[0]

	byDef, err := documentOf(def)
	if err != nil {
		t.Fatalf("the IndexDef spelling does not build: %v", err)
	}

	if string(byDef) != string(document) {
		t.Errorf("Columns and IndexDef spellings diverge\ncolumns %s\n   def %s", document, byDef)
	}
}

func TestDropIndexRecordsTheWholeDefinition(t *testing.T) {
	built := newSchema(nil, version, Up, ModeApply).
		Table("users").
		DropIndex("uq_users_live_email").
		Was(IndexDef{Keys: []IndexKey{Expr("lower(email)")}, Where: "deleted_at IS NULL",
			Unique: true}).build.ops[0]

	want := DropIndex{Table: "users", Name: "uq_users_live_email",
		From: &IndexDef{Keys: []IndexKey{{Expression: "lower(email)"}}, Where: "deleted_at IS NULL",
			Unique: true}}

	assertSameBytes(t, built, want)
}

func TestAnIndexThatNamesItsKeyTwoWaysOrBlankOrEmptyIsRefused(t *testing.T) {
	cases := []struct {
		why  string
		op   Operation
		says string
	}{
		{"unique over plain columns is add_unique",
			AddIndex{Table: "t", Name: "i", Columns: []string{"c"}, Unique: true}, "add_unique"},
		{"keys without an expression is columns",
			AddIndex{Table: "t", Name: "i", Keys: []IndexKey{{Column: "c"}}}, "key with an expression"},
		{"a key part is two things",
			AddIndex{Table: "t", Name: "i", Keys: []IndexKey{{Column: "c", Expression: "lower(c)"}}},
			"exactly one"},
		{"a key part names a whitespace column alongside an expression",
			AddIndex{Table: "t", Name: "i", Keys: []IndexKey{{Column: " ", Expression: "lower(c)"}}},
			"exactly one"},
		{"a blank predicate",
			AddIndex{Table: "t", Name: "i", Columns: []string{"c"}, Where: "   "}, "where is blank"},
		{"both columns and keys",
			AddIndex{Table: "t", Name: "i", Columns: []string{"c"}, Keys: []IndexKey{Expr("lower(c)")}},
			"not both"},
	}

	for _, c := range cases {
		t.Run(c.why, func(t *testing.T) {
			_, err := documentsOf([]Operation{c.op})
			if err == nil {
				t.Fatalf("this SDK would have sent it: %+v", c.op)
			}

			if !strings.Contains(err.Error(), c.says) {
				t.Errorf("the refusal does not say %q: %v", c.says, err)
			}
		})
	}
}
