package fold_test

import (
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/diff"
	"github.com/tosunlab/migr/internal/fold"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

func identityTickets(t *testing.T, identity ir.Identity, spelling string) ir.Operations {
	t.Helper()

	return ir.Operations{ir.CreateTable{Table: "tickets", Columns: []ir.Column{
		{Name: "id", Type: logical(t, spelling), Identity: identity},
		{Name: "title", Type: logical(t, "string(64)")},
	}, PrimaryKey: []string{"id"}}}
}

func TestAnIdentityFoldsNumberingAndAnAlterationNoIdentityCanTakeIsRefused(t *testing.T) {
	held, refused := fold.Forward(schema.Snapshot{}, identityTickets(t, ir.IdentityAlways, "int32"))
	if len(refused) > 0 {
		t.Fatalf("folding an identity key refused: %v", refused)
	}

	table, _ := held.Table("tickets")
	if id, _ := table.Column("id"); id.Identity != schema.IdentityAlways {
		t.Fatalf("the identity folded as %+v", id)
	}

	widened, refused := fold.Forward(held, ir.Operations{ir.AlterColumn{Table: "tickets", Column: "id",
		Type: new(logical(t, "int64"))}})
	table, _ = widened.Table("tickets")

	if id, _ := table.Column("id"); len(refused) > 0 || id.Identity != schema.IdentityAlways || id.Type.String() != "int64" {
		t.Errorf("widening an identity folded as %+v, refused %v", id, refused)
	}

	for name, op := range map[string]ir.AlterColumn{
		"made nullable":   {Table: "tickets", Column: "id", Nullable: new(true)},
		"given a default": {Table: "tickets", Column: "id", Default: ir.Literal("7")},
		"retyped to text": {Table: "tickets", Column: "id", Type: new(logical(t, "text"))},
	} {
		if _, refused := fold.Forward(held, ir.Operations{op}); len(refused) != 1 || !strings.Contains(refused[0].Describe(), "identity") {
			t.Errorf("an identity %s folded as %v", name, refused)
		}
	}
}

func TestTheDifferBuildsAnIdentityAndRefusesToStartStopOrChangeOneInPlace(t *testing.T) {
	for _, identity := range []ir.Identity{ir.IdentityByDefault, ir.IdentityAlways} {
		desired, _ := fold.Forward(schema.Snapshot{}, identityTickets(t, identity, "int64"))

		ops, refused := diff.Diff(schema.Snapshot{}, desired, diff.Renames{})
		if len(refused) > 0 || len(ops) != 1 || ops[0].(ir.CreateTable).Columns[0].Identity != identity {
			t.Errorf("building an identity %s proposed %v and refused %v", identity, ops, refused)
		}
	}

	numbered := func(identity ir.Identity, spelling string) schema.Snapshot {
		held, _ := fold.Forward(schema.Snapshot{}, identityTickets(t, identity, spelling))
		return held
	}

	for name, pair := range map[string][2]schema.Snapshot{
		"started": {numbered("", "int64"), numbered(ir.IdentityByDefault, "int64")},
		"stopped": {numbered(ir.IdentityAlways, "int64"), numbered("", "int64")},
		"changed": {numbered(ir.IdentityByDefault, "int64"), numbered(ir.IdentityAlways, "int64")},
	} {
		ops, refused := diff.Diff(pair[0], pair[1], diff.Renames{})
		if len(ops) != 0 || len(refused) != 1 || !strings.Contains(refused[0].Reason, "raw operation") {
			t.Errorf("an identity %s proposed %v and refused %v", name, ops, refused)
		}
	}

	ops, refused := diff.Diff(numbered(ir.IdentityByDefault, "int32"), numbered(ir.IdentityByDefault, "int64"), diff.Renames{})
	if len(refused) != 0 || len(ops) != 1 || ops[0].Kind() != ir.KindAlterColumn {
		t.Errorf("widening an identity proposed %v and refused %v, want one alter_column", ops, refused)
	}
}
