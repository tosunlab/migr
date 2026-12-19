package migr

import (
	"strings"
	"testing"

	"github.com/tosunlab/migr/sdk/go/internal/wire"
)

func TestAnIdentityColumnRaisesTheVersionToFour(t *testing.T) {
	plain := AddColumn{Table: "t", Column: Column{Name: "c", Type: Int64()}}
	if got := since(plain); got != 1 {
		t.Errorf("a plain column needs irVersion %d, want 1", got)
	}

	identity := []Operation{
		CreateTable{Table: "t", Columns: []Column{{Name: "id", Type: Int64(),
			Identity: IdentityByDefault}}},
		AddColumn{Table: "t", Column: Column{Name: "id", Type: Int64(),
			Identity: IdentityAlways}},
		DropTable{Table: "t", From: &TableDef{Columns: []Column{{Name: "id", Type: Int64(),
			Identity: IdentityByDefault}}}},
		DropColumn{Table: "t", Column: "id", From: &Column{Name: "id", Type: Int64(),
			Identity: IdentityAlways}},
	}

	for _, op := range identity {
		if got := since(op); got != 4 {
			t.Errorf("a %s carrying an identity column needs irVersion %d, want 4", op.Kind(), got)
		}
	}

	if wire.IRVersion < 4 {
		t.Errorf("this SDK emits identity columns and states it emits up to irVersion %d", wire.IRVersion)
	}
}

func TestTheBuilderNumbersAnIdentityKeyOfANewTable(t *testing.T) {
	built := newSchema(nil, version, Up, ModeApply).
		CreateTable("tickets").
		Column("id", Int64()).Identity().
		Column("title", String(255)).
		PrimaryKey("id").build.ops[0]

	want := CreateTable{Table: "tickets", Columns: []Column{
		{Name: "id", Type: Int64(), Identity: IdentityByDefault},
		{Name: "title", Type: String(255)},
	}, PrimaryKey: []string{"id"}}

	assertSameBytes(t, built, want)
}

func TestTheBuilderNumbersAnAlwaysIdentityAddedColumn(t *testing.T) {
	built := newSchema(nil, version, Up, ModeApply).
		Table("users").
		AddColumn("number", Int64()).IdentityAlways().build.ops[0]

	want := AddColumn{Table: "users", Column: Column{Name: "number", Type: Int64(),
		Identity: IdentityAlways}}

	assertSameBytes(t, built, want)
}

func TestAnIdentityColumnNamesItsCounterLegally(t *testing.T) {
	cases := []struct {
		why  string
		col  Column
		says string
	}{
		{"an unknown identity", Column{Name: "id", Type: Int64(), Identity: "sometimes"},
			"neither"},
		{"a non-integer identity", Column{Name: "id", Type: Text(), Identity: IdentityByDefault},
			"numbers an int16, int32 or int64"},
		{"a nullable identity", Column{Name: "id", Type: Int64(), Nullable: true, Identity: IdentityByDefault},
			"cannot be nullable"},
		{"a defaulted identity", Column{Name: "id", Type: Int64(), Default: Literal("1"), Identity: IdentityByDefault},
			"takes no default"},
		{"a generated identity", Column{Name: "id", Type: Int64(), Identity: IdentityByDefault,
			Generated: &Generated{Expression: "x", Storage: StorageStored}},
			"either generated or an identity"},
	}

	for _, c := range cases {
		t.Run(c.why, func(t *testing.T) {
			op := AddColumn{Table: "t", Column: c.col}

			_, err := documentsOf([]Operation{op})
			if err == nil {
				t.Fatalf("this SDK would have sent it: %+v", op)
			}

			if !strings.Contains(err.Error(), c.says) {
				t.Errorf("the refusal does not say %q: %v", c.says, err)
			}
		})
	}
}
