package engine

import (
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

func TestARecordedExtensionVersionIsJudgedAgainstTheInstalledOne(t *testing.T) {
	live := &schema.Snapshot{Extensions: []schema.Extension{
		{Name: "hstore", ExtensionDef: schema.ExtensionDef{Version: new("1.4")}},
		{Name: "pgcrypto", ExtensionDef: schema.ExtensionDef{Version: new("1.3")}},
		{Name: "odd", ExtensionDef: schema.ExtensionDef{Version: new("1.0")},
			Beyond: &schema.Unrepresented{Detail: "it is installed into another schema"}},
	}}

	cases := []struct {
		name string
		op   ir.Operation
		want string
	}{
		{"a drop recording another version", ir.DropExtension{Extension: "hstore",
			From: &ir.ExtensionDef{Version: new("1.8")}}, `recorded version ("1.8") is not the one installed ("1.4")`},
		{"a drop of one a reinstall cannot restore", ir.DropExtension{Extension: "odd",
			From: &ir.ExtensionDef{}}, "into another schema"},
		{"an extension already installed", ir.CreateExtension{Extension: "pgcrypto"},
			`already holds an extension "pgcrypto"`},
	}

	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			found := statedBy(one.op, live)
			if !strings.Contains(strings.Join(found, "\n"), one.want) {
				t.Errorf("judged %q, want one saying %q", found, one.want)
			}
		})
	}

	for _, agreeing := range []ir.Operation{
		ir.DropExtension{Extension: "hstore", From: &ir.ExtensionDef{Version: new("1.4")}},
		ir.DropExtension{Extension: "pgcrypto", From: &ir.ExtensionDef{Version: new("1.3")}},
		ir.DropExtension{Extension: "hstore", From: &ir.ExtensionDef{}},
		ir.CreateExtension{Extension: "citext"},
	} {
		if found := statedBy(agreeing, live); len(found) != 0 {
			t.Errorf("%#v agrees with the live schema and was judged %q", agreeing, found)
		}
	}
}

func TestAnExtensionNamedLikeATableIsNotMovedByThatTable(t *testing.T) {
	book := newLedger()
	book.touch(ir.CreateTable{Table: "pgcrypto"})

	if book.moved(ir.DropExtension{Extension: "pgcrypto"}) {
		t.Error("a table named pgcrypto moved the extension pgcrypto; their names are separate namespaces")
	}

	book.touch(ir.CreateExtension{Extension: "hstore"})

	if !book.moved(ir.DropExtension{Extension: "hstore"}) {
		t.Error("creating hstore earlier in the list did not move a later drop of it")
	}
}
