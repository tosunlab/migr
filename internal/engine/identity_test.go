package engine

import (
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

func numberedUsers(t *testing.T, identity schema.Identity) *schema.Snapshot {
	t.Helper()

	live := usersSchema(t)
	live.Tables[0].Columns[0].Identity = identity

	return live
}

func TestAnIdentityIsNeverAlteredIntoWhatNoIdentityCanBe(t *testing.T) {
	live := numberedUsers(t, schema.IdentityByDefault)

	for name, op := range map[string]ir.AlterColumn{
		"made nullable":   {Table: "users", Column: "id", Nullable: new(true)},
		"given a default": {Table: "users", Column: "id", Default: ir.Literal("7")},
		"retyped to text": {Table: "users", Column: "id", Type: new(mustType(t, "text"))},
	} {
		found := Unrestorable(ir.Operations{op}, live)
		if len(found) != 1 || found[0].Sense != SenseStated || !strings.Contains(found[0].Detail, "identity by_default") {
			t.Errorf("an identity %s reported %v", name, details(found))
		}
	}

	narrowed := ir.AlterColumn{Table: "users", Column: "id", Type: new(mustType(t, "int32")),
		From: &ir.ColumnState{Type: new(mustType(t, "int64"))}}
	if found := Unrestorable(ir.Operations{narrowed}, live); len(found) != 0 {
		t.Errorf("retyping an identity between integers reported %v", details(found))
	}

	if found := Unrestorable(ir.Operations{ir.AlterColumn{Table: "users", Column: "note", Default: ir.Literal("x")}}, live); len(found) != 0 {
		t.Errorf("a default on the table's other column reported %v", details(found))
	}
}

func TestADataWriteIntoAnIdentityAlwaysIsRefusedAndIntoAByDefaultOneIsNot(t *testing.T) {
	backfill := ir.DataBackfill{Table: "users", Column: "id", Type: mustType(t, "int64"), Value: ir.Literal("1")}

	if found := Unrestorable(ir.Operations{backfill}, numberedUsers(t, schema.IdentityAlways)); len(found) != 1 ||
		!strings.Contains(found[0].Detail, "identity always") {
		t.Errorf("a backfill of an identity always reported %v", details(found))
	}

	if found := Unrestorable(ir.Operations{backfill}, numberedUsers(t, schema.IdentityByDefault)); len(found) != 0 {
		t.Errorf("a backfill of an identity by default reported %v", details(found))
		t.Log("The engine keeps a value it is given, and the driver leaves the counter past it.")
	}
}

func TestARecordedColumnWhoseIdentityTheLiveOneContradictsIsReported(t *testing.T) {
	recorded := ir.Column{Name: "id", Type: mustType(t, "int64"), Identity: ir.IdentityAlways}
	drop := ir.DropColumn{Table: "users", Column: "id", From: &recorded}

	for live, want := range map[schema.Identity]int{schema.IdentityAlways: 0, schema.IdentityByDefault: 1, "": 1} {
		found := Stated(Unrestorable(ir.Operations{drop}, numberedUsers(t, live)))

		reported := 0
		for _, one := range found {
			if strings.Contains(one.Detail, "identity always") {
				reported++
			}
		}

		if reported != want {
			t.Errorf("a recorded identity always over a live %q one reported %v", live, details(found))
		}
	}
}
