package migr

import (
	"strings"
	"testing"

	"github.com/tosunlab/migr/sdk/go/internal/wire"
)

func TestAGeneratedColumnRaisesTheVersionToFour(t *testing.T) {
	plain := AddColumn{Table: "t", Column: Column{Name: "c", Type: Text()}}
	if got := since(plain); got != 1 {
		t.Errorf("a plain column needs irVersion %d, want 1", got)
	}

	generated := []Operation{
		CreateTable{Table: "t", Columns: []Column{{Name: "c", Type: Text(),
			Generated: &Generated{Expression: "lower(x)", Storage: StorageStored}}}},
		AddColumn{Table: "t", Column: Column{Name: "c", Type: Text(),
			Generated: &Generated{Expression: "lower(x)", Storage: StorageVirtual}}},
		DropTable{Table: "t", From: &TableDef{Columns: []Column{{Name: "c", Type: Text(),
			Generated: &Generated{Expression: "lower(x)", Storage: StorageStored}}}}},
		DropColumn{Table: "t", Column: "c", From: &Column{Name: "c", Type: Text(),
			Generated: &Generated{Expression: "lower(x)", Storage: StorageVirtual}}},
	}

	for _, op := range generated {
		if got := since(op); got != 4 {
			t.Errorf("a %s carrying a generated column needs irVersion %d, want 4", op.Kind(), got)
		}
	}

	if wire.IRVersion < 4 {
		t.Errorf("this SDK emits generated columns and states it emits up to irVersion %d", wire.IRVersion)
	}
}

func TestTheBuilderGeneratesAStoredColumnOfANewTable(t *testing.T) {
	built := newSchema(nil, version, Up, ModeApply).
		CreateTable("users").
		Column("price", Int64()).
		Column("tax", Int64()).GeneratedStored("price * 0.2").
		PrimaryKey("price").build.ops[0]

	want := CreateTable{Table: "users", Columns: []Column{
		{Name: "price", Type: Int64()},
		{Name: "tax", Type: Int64(), Generated: &Generated{Expression: "price * 0.2",
			Storage: StorageStored}},
	}, PrimaryKey: []string{"price"}}

	assertSameBytes(t, built, want)
}

func TestTheBuilderGeneratesAVirtualAddedColumn(t *testing.T) {
	built := newSchema(nil, version, Up, ModeApply).
		Table("users").
		AddColumn("initials", String(4)).Null().GeneratedVirtual("left(name, 1)").build.ops[0]

	want := AddColumn{Table: "users", Column: Column{Name: "initials", Type: String(4),
		Nullable: true, Generated: &Generated{Expression: "left(name, 1)", Storage: StorageVirtual}}}

	assertSameBytes(t, built, want)
}

func TestAGeneratedColumnWithADefaultIsRefused(t *testing.T) {
	op := AddColumn{Table: "t", Column: Column{Name: "c", Type: Text(), Default: Literal("x"),
		Generated: &Generated{Expression: "lower(x)", Storage: StorageStored}}}

	_, err := documentsOf([]Operation{op})
	if err == nil {
		t.Fatal("a generated column that also states a default was emitted")
	}

	if !strings.Contains(err.Error(), "no default") {
		t.Errorf("the refusal does not say a generated column takes no default: %v", err)
	}
}

func TestAGeneratedColumnNamesWhatItComputesAndWhereItKeepsIt(t *testing.T) {
	cases := []struct {
		why  string
		gen  *Generated
		says string
	}{
		{"a blank expression", &Generated{Expression: "  ", Storage: StorageStored},
			"expression is required"},
		{"an unknown storage", &Generated{Expression: "lower(x)", Storage: "cached"},
			"neither"},
	}

	for _, c := range cases {
		t.Run(c.why, func(t *testing.T) {
			op := AddColumn{Table: "t", Column: Column{Name: "c", Type: Text(), Generated: c.gen}}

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

func TestCombiningGeneratedAndDefaultInTheBuilderFailsAtApply(t *testing.T) {
	err := newSchema(counting{}, version, Up, ModeApply).
		Table("users").
		AddColumn("tax", Int64()).Default(Literal("0")).GeneratedStored("price * 0.2").
		Apply(t.Context())
	if err == nil {
		t.Fatal("a generated column that also set a default was emitted")
	}

	if !strings.Contains(err.Error(), "no default") {
		t.Errorf("the failure does not name the conflict: %v", err)
	}
}
