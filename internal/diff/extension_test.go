package diff

import (
	"slices"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

func TestExtensionsAreCreatedInNameOrderAndDroppedInReverse(t *testing.T) {
	cube, earth := schema.Extension{Name: "cube"}, schema.Extension{Name: "earthdistance"}

	created, refused := Diff(users(t), extendedUsers(t, earth, cube), Renames{})
	if len(refused) > 0 {
		t.Fatalf("refused %v", refused)
	}

	dropped, _ := Diff(extendedUsers(t, earth, cube), users(t), Renames{})

	want := ir.Operations{ir.CreateExtension{Extension: "cube"}, ir.CreateExtension{Extension: "earthdistance"}}
	if !slices.EqualFunc(created, want, sameOp) {
		t.Errorf("created %v, want %v", created, want)
	}

	wantDropped := ir.Operations{
		ir.DropExtension{Extension: "earthdistance", From: &ir.ExtensionDef{}},
		ir.DropExtension{Extension: "cube", From: &ir.ExtensionDef{}},
	}
	if !slices.EqualFunc(dropped, wantDropped, sameOp) {
		t.Errorf("dropped %v, want %v", dropped, wantDropped)
	}

	t.Log("earthdistance requires cube, as an extension requiring another usually sorts after it,")
	t.Log("so name order creates the required one first and the reverse drops it last.")
}

func TestAnExtensionIsCreatedBeforeTheTablesAndDroppedAfterThem(t *testing.T) {
	ops, _ := Diff(empty(), extendedUsers(t, schema.Extension{Name: "pgcrypto"}), Renames{})
	if len(ops) == 0 || ops[0].Kind() != ir.KindCreateExtension {
		t.Errorf("created %v, want the extension first, before anything that may use it", kindsOf(ops))
	}

	ops, _ = Diff(extendedUsers(t, schema.Extension{Name: "pgcrypto"}), empty(), Renames{})
	if len(ops) == 0 || ops[len(ops)-1].Kind() != ir.KindDropExtension {
		t.Errorf("dropped %v, want the extension last, after everything that may use it", kindsOf(ops))
	}
}

func TestAnExtensionAtAnotherVersionIsRefusedRatherThanReinstalled(t *testing.T) {
	from := extendedUsers(t, schema.Extension{Name: "hstore", ExtensionDef: schema.ExtensionDef{
		Version: new("1.4")}})
	to := extendedUsers(t, schema.Extension{Name: "hstore", ExtensionDef: schema.ExtensionDef{
		Version: new("1.8")}})

	ops, refused := Diff(from, to, Renames{})
	if len(ops) != 0 {
		t.Errorf("proposed %v; dropping and recreating an extension drops what it installed", kindsOf(ops))
	}

	if len(refused) != 1 || refused[0].Subject != "hstore" ||
		!strings.Contains(refused[0].Reason, `installed at version "1.4" and wanted at version "1.8"`) ||
		!strings.Contains(refused[0].Reason, "Leave the version out") {
		t.Errorf("refused %v, want one refusal naming both versions and what to do", refused)
	}
}

func TestAnExtensionCreatedWithNoVersionAgreesWithTheVersionAServerReads(t *testing.T) {
	live := extendedUsers(t, schema.Extension{Name: "pgcrypto", ExtensionDef: schema.ExtensionDef{
		Version: new("1.3")}})

	for name, pair := range map[string][2]schema.Snapshot{
		"live to declared": {live, extendedUsers(t, schema.Extension{Name: "pgcrypto"})},
		"declared to live": {extendedUsers(t, schema.Extension{Name: "pgcrypto"}), live},
	} {
		ops, refused := Diff(pair[0], pair[1], Renames{})
		if len(ops) != 0 || len(refused) != 0 {
			t.Errorf("%s: proposed %v and refused %v for an extension the declaration left unpinned",
				name, kindsOf(ops), refused)
		}
	}

	dropped, _ := Diff(live, users(t), Renames{})
	want := ir.Operations{ir.DropExtension{Extension: "pgcrypto", From: &ir.ExtensionDef{Version: new("1.3")}}}

	if !slices.EqualFunc(dropped, want, sameOp) {
		t.Errorf("dropped %v, want the drop to record the version the server read, so its undo is exact", dropped)
	}
}

// sameOp reports whether two operations are the same, by the bytes each renders.
func sameOp(a, b ir.Operation) bool {
	left, errLeft := ir.Operations{a}.MarshalJSON()
	right, errRight := ir.Operations{b}.MarshalJSON()

	return errLeft == nil && errRight == nil && string(left) == string(right)
}
