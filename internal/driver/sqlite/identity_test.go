package sqlite

import (
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/capability"
	"github.com/tosunlab/migr/internal/diff"
	"github.com/tosunlab/migr/internal/fold"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// refusedTogether asserts the compiler and the capability declaration refuse an operation for one reason.
func refusedTogether(t *testing.T, op ir.Operation) {
	t.Helper()

	refusal := refusalFor(t, op)
	verdict := linked(t).verdict(op)

	if verdict.Support() != capability.SupportUnsupported {
		t.Fatalf("%s compiles to a refusal but the verdict is %s", op.Kind(), verdict.Support())
	}

	if verdict.Reason() != refusal.Reason {
		t.Errorf("%s: the verdict and the refusal name different reasons\n  verdict: %s\n  refusal: %s",
			op.Kind(), verdict.Reason(), refusal.Reason)
	}
}

// identityKey is a create_table whose sole primary key is an int64 identity of the given kind.
func identityKey(t *testing.T, identity ir.Identity) ir.CreateTable {
	t.Helper()

	return ir.CreateTable{Table: "tickets", Columns: []ir.Column{
		{Name: "id", Type: mustType(t, "int64"), Identity: identity},
		{Name: "title", Type: mustType(t, "string(255)")},
	}, PrimaryKey: []string{"id"}}
}

func TestAnIdentityByDefaultKeyIsTheRowidAliasWithAutoincrement(t *testing.T) {
	op := identityKey(t, ir.IdentityByDefault)

	sql := only(t, op)

	if !strings.Contains(sql, `"id" INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL`) {
		t.Errorf("the identity key did not render as a rowid alias:\n%s", sql)
	}

	if strings.Contains(sql, "PRIMARY KEY (") {
		t.Errorf("the rowid alias kept a separate table-level primary key, which SQLite refuses:\n%s", sql)
	}

	if verdict := linked(t).verdict(op); !verdict.Allowed() {
		t.Errorf("the compiler builds the identity key but the verdict refuses it: %s", verdict.Reason())
	}

	t.Log("SQLite numbers an identity through its rowid, and only INTEGER PRIMARY KEY AUTOINCREMENT")
	t.Log("gives a column that rowid and the counter that never reuses an id.")
}

func TestAnAlwaysIdentityIsRefusedAndTheVerdictAgrees(t *testing.T) {
	refusedTogether(t, identityKey(t, ir.IdentityAlways))

	refusedTogether(t, ir.AddColumn{Table: "users", Column: ir.Column{
		Name: "number", Type: mustType(t, "int64"), Identity: ir.IdentityAlways}})

	t.Log("AUTOINCREMENT keeps any value an insert gives, so SQLite cannot enforce always: an")
	t.Log("honest Unsupported is better than a rowid alias pretending to refuse a given value.")
}

func TestAnIdentityThatIsNotTheSoleKeyIsRefused(t *testing.T) {
	notInKey := ir.CreateTable{Table: "tickets", Columns: []ir.Column{
		{Name: "id", Type: mustType(t, "int64"), Identity: ir.IdentityByDefault},
		{Name: "title", Type: mustType(t, "string(255)")},
	}, PrimaryKey: []string{"title"}}

	composite := ir.CreateTable{Table: "tickets", Columns: []ir.Column{
		{Name: "id", Type: mustType(t, "int64"), Identity: ir.IdentityByDefault},
		{Name: "title", Type: mustType(t, "string(255)")},
	}, PrimaryKey: []string{"id", "title"}}

	refusedTogether(t, notInKey)
	refusedTogether(t, composite)
}

func TestAnIdentityNarrowerThanInt64IsRefused(t *testing.T) {
	op := ir.CreateTable{Table: "tickets", Columns: []ir.Column{
		{Name: "id", Type: mustType(t, "int32"), Identity: ir.IdentityByDefault},
	}, PrimaryKey: []string{"id"}}

	refusedTogether(t, op)

	t.Log("The rowid is always 64-bit, so declaring a narrower column INTEGER to reach AUTOINCREMENT")
	t.Log("would change its type and the next diff would read it back as something else.")
}

func TestAddingAnIdentityColumnIsRefusedAndTheVerdictAgrees(t *testing.T) {
	op := ir.AddColumn{Table: "users", Column: ir.Column{
		Name: "number", Type: mustType(t, "int64"), Identity: ir.IdentityByDefault}}

	refusedTogether(t, op)

	t.Log("A rowid alias with AUTOINCREMENT is declared only in CREATE TABLE, and ALTER TABLE ADD")
	t.Log("COLUMN adds no PRIMARY KEY column, so there is no honest way to add an identity after.")
}

func TestAnAutoincrementColumnReadsBackAsAnIdentityWithNoFinding(t *testing.T) {
	c := openFile(t)

	apply(t, c, identityKey(t, ir.IdentityByDefault))

	id := columnIn(t, tableIn(t, introspect(t, c), "tickets"), "id")

	if id.Identity != ir.IdentityByDefault {
		t.Errorf("the rowid alias read back as identity %q, want %q", id.Identity, ir.IdentityByDefault)
	}

	if id.Nullable || id.Default != nil || id.Generated != nil || id.Beyond != nil {
		t.Errorf("the identity column carried something a projection would propose away: %+v", id)
	}

	if !strings.HasPrefix(id.Type.String(), "int64") {
		t.Errorf("the identity column read back as %s, want int64", id.Type)
	}
}

func TestAPlainIntegerPrimaryKeyIsNotAnIdentity(t *testing.T) {
	c := openFile(t)

	apply(t, c, ir.CreateTable{Table: "tickets", Columns: []ir.Column{
		{Name: "id", Type: mustType(t, "int64")},
		{Name: "title", Type: mustType(t, "string(255)")},
	}, PrimaryKey: []string{"id"}})

	table := tableIn(t, introspect(t, c), "tickets")
	id := columnIn(t, table, "id")

	if id.Identity != "" {
		t.Errorf("a plain INTEGER PRIMARY KEY read back as identity %q, which no AUTOINCREMENT declared", id.Identity)
	}

	if !strings.HasPrefix(id.Type.String(), "int64") {
		t.Errorf("the plain key read back as %s, want int64", id.Type)
	}

	if table.PrimaryKey == nil || len(table.PrimaryKey.Columns) != 1 || table.PrimaryKey.Columns[0] != "id" {
		t.Errorf("the plain key read back as %+v, want a key over id", table.PrimaryKey)
	}
}

func TestAnIdentityTableRoundTripsThroughFold(t *testing.T) {
	c := openFile(t)

	ops := ir.Operations{identityKey(t, ir.IdentityByDefault)}
	for _, op := range ops {
		apply(t, c, op)
	}

	built := *introspect(t, c)

	projected, unfoldable := fold.Forward(schema.Snapshot{}, ops)
	for _, one := range unfoldable {
		t.Fatalf("the identity operations will not fold: %s", one.Describe())
	}

	proposed, refused := diff.Diff(built, fold.Comparable(built, projected), diff.Renames{})
	if len(proposed) > 0 || len(refused) > 0 {
		t.Errorf("a projection of the identity operations proposes %v and refuses %v against the reading",
			proposed, refused)
	}

	t.Log("Create, read back, project the same create forward: the differ proposes nothing, so the")
	t.Log("snapshot this engine reads is the one a migration asked for.")
}

func TestAHandWrittenAutoincrementTableYieldsValidDiffs(t *testing.T) {
	c := openFile(t)

	exec(t, c, `CREATE TABLE "notes" ("id" INTEGER PRIMARY KEY AUTOINCREMENT, "body" TEXT NOT NULL)`)

	built := *introspect(t, c)

	id := columnIn(t, tableIn(t, &built, "notes"), "id")
	if id.Identity != ir.IdentityByDefault || id.Nullable {
		t.Errorf("the canonical AUTOINCREMENT column read back as %+v, want identity by_default and NOT NULL", id)
	}

	validate(t, "create a baseline builds", creates(t, schema.Snapshot{}, built))

	drops := creates(t, built, schema.Snapshot{})
	validate(t, "drop the table", drops)

	back, err := ir.ReverseAll(drops)
	if err != nil {
		t.Fatalf("reversing the drop of the hand-written table: %v", err)
	}

	validate(t, "rebuild the table from the drop's record", back)

	t.Log("The canonical AUTOINCREMENT spelling has pragma notnull 0, but a rowid alias never holds")
	t.Log("NULL: reading it as nullable made migr baseline refuse its own create_table as an")
	t.Log("identity that could be null. Reading it NOT NULL is what lets every derived op validate.")
}

// creates returns the operations the differ proposes to turn one snapshot into another.
func creates(t *testing.T, from, to schema.Snapshot) ir.Operations {
	t.Helper()

	ops, refused := diff.Diff(from, to, diff.Renames{})
	for _, one := range refused {
		t.Fatalf("the differ refused: %s", one.Describe())
	}

	return ops
}

// validate fails the test when any operation in a set is not a well-formed IR operation.
func validate(t *testing.T, what string, ops ir.Operations) {
	t.Helper()

	if len(ops) == 0 {
		t.Fatalf("%s: the differ proposed no operations", what)
	}

	for _, op := range ops {
		if err := op.Validate(); err != nil {
			t.Errorf("%s: %s does not validate: %v", what, op.Kind(), err)
		}
	}
}
