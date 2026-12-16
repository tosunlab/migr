package postgres

import (
	"errors"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/ir"
)

// sql compiles an operation that is expected to succeed, and returns each statement's text.
func sql(t *testing.T, op ir.Operation) []string {
	t.Helper()

	stmts, err := compile(op)
	if err != nil {
		t.Fatalf("%s: %v", op.Kind(), err)
	}

	texts := make([]string, len(stmts))
	for i, stmt := range stmts {
		texts[i] = stmt.SQL
	}

	return texts
}

// refusalFor compiles an operation that is expected to be refused, and returns the refusal.
func refusalFor(t *testing.T, op ir.Operation) *driver.UnsupportedError {
	t.Helper()

	stmts, err := compile(op)
	if err == nil {
		t.Fatalf("%s compiled to %d statements where a refusal was expected", op.Kind(), len(stmts))
	}

	var refusal *driver.UnsupportedError
	if !errors.As(err, &refusal) {
		t.Fatalf("%s failed with %v, which is not a refusal an operator can act on", op.Kind(), err)
	}

	return refusal
}

func TestACreateTableCarryingCommentsEmitsThemAfterTheTable(t *testing.T) {
	comment := func(text string) *string { return &text }

	statements := sql(t, ir.CreateTable{
		Table: "users",
		Columns: []ir.Column{
			{Name: "id", Type: mustType(t, "uuid")},
			{Name: "email", Type: mustType(t, "string(255)"), Comment: comment("the login")},
		},
		Comment: comment("everyone who can sign in"),
	})

	want := []string{
		"CREATE TABLE \"users\" (\n    \"id\" uuid NOT NULL,\n    \"email\" varchar(255) NOT NULL\n);",
		`COMMENT ON TABLE "users" IS 'everyone who can sign in';`,
		`COMMENT ON COLUMN "users"."email" IS 'the login';`,
	}

	if len(statements) != len(want) {
		t.Fatalf("got %d statements, want %d: %v", len(statements), len(want), statements)
	}

	for i := range want {
		if statements[i] != want[i] {
			t.Errorf("statement %d is %s, want %s", i+1, statements[i], want[i])
		}
	}

	t.Log("The table comment comes before the column comments, and a column with no comment")
	t.Log("emits none, so the order follows the columns the table declared.")
}

func TestACreateTableWithNoCommentsEmitsOnlyTheTable(t *testing.T) {
	statements := sql(t, ir.CreateTable{
		Table:   "users",
		Columns: []ir.Column{{Name: "id", Type: mustType(t, "uuid")}},
	})

	if len(statements) != 1 {
		t.Fatalf("a create_table with no comments compiled to %d statements: %v",
			len(statements), statements)
	}
}

func TestAnAddColumnCarryingACommentEmitsItAfterTheColumn(t *testing.T) {
	comment := "where receipts go, o'clock"

	statements := sql(t, ir.AddColumn{Table: "users", Column: ir.Column{
		Name: "email", Type: mustType(t, "string(255)"), Nullable: true, Comment: &comment,
	}})

	want := []string{
		`ALTER TABLE "users" ADD COLUMN "email" varchar(255);`,
		`COMMENT ON COLUMN "users"."email" IS 'where receipts go, o''clock';`,
	}

	if len(statements) != len(want) {
		t.Fatalf("got %d statements, want %d: %v", len(statements), len(want), statements)
	}

	for i := range want {
		if statements[i] != want[i] {
			t.Errorf("statement %d is %s, want %s", i+1, statements[i], want[i])
		}
	}
}

func TestACommentHoldingANulByteIsRefusedWhereverItAppears(t *testing.T) {
	nul := "a comment\x00with a NUL"

	refusalFor(t, ir.CreateTable{Table: "users",
		Columns: []ir.Column{{Name: "id", Type: mustType(t, "uuid")}}, Comment: &nul})
	refusalFor(t, ir.CreateTable{Table: "users",
		Columns: []ir.Column{{Name: "id", Type: mustType(t, "uuid"), Comment: &nul}}})
	refusalFor(t, ir.AddColumn{Table: "users",
		Column: ir.Column{Name: "email", Type: mustType(t, "string(255)"), Comment: &nul}})
	refusalFor(t, ir.SetComment{Table: "users", Comment: &nul})

	t.Log("A comment is written into the statement as a literal, so a NUL byte would end the")
	t.Log("statement at the C-string boundary -- the same refusal a NUL default or identifier gets.")
}

func TestAlterColumnEmitsItsChangesInAFixedOrder(t *testing.T) {
	nullable := false
	typ := mustType(t, "string(64)")

	statements := sql(t, ir.AlterColumn{
		Table:    "users",
		Column:   "status",
		Type:     &typ,
		Nullable: &nullable,
		Default:  ir.Literal("draft"),
	})

	want := []string{
		`ALTER TABLE "users" ALTER COLUMN "status" TYPE varchar(64);`,
		`ALTER TABLE "users" ALTER COLUMN "status" SET NOT NULL;`,
		`ALTER TABLE "users" ALTER COLUMN "status" SET DEFAULT 'draft';`,
	}

	if len(statements) != len(want) {
		t.Fatalf("got %d statements, want %d: %v", len(statements), len(want), statements)
	}

	for i, stmt := range statements {
		if stmt != want[i] {
			t.Errorf("statement %d is %s, want %s", i+1, stmt, want[i])
		}
	}

	t.Log("Type first is not cosmetic: SET NOT NULL against a column being retyped has to run")
	t.Log("after the retype, and a default has to be expressible in the new type. A fixed order")
	t.Log("is also what makes the golden file reproducible (invariant #8).")
}

func TestAlterColumnDroppingADefaultSaysSoExplicitly(t *testing.T) {
	statements := sql(t, ir.AlterColumn{Table: "users", Column: "status", DropDefault: true})

	if len(statements) != 1 || statements[0] != `ALTER TABLE "users" ALTER COLUMN "status" DROP DEFAULT;` {
		t.Errorf("compiled to %v", statements)
	}
}

func TestAlterColumnThatAsksForNothingIsRefused(t *testing.T) {
	refusalFor(t, ir.AlterColumn{Table: "users", Column: "status"})

	t.Log("Compile does not validate, so an operation requesting no change would compile to an")
	t.Log("empty statement list -- success, with the migration having run nothing.")
}

func TestAlterColumnThatBothSetsAndDropsADefaultIsRefused(t *testing.T) {
	refusalFor(t, ir.AlterColumn{
		Table:       "users",
		Column:      "status",
		Default:     ir.Literal("draft"),
		DropDefault: true,
	})

	t.Log("Emitting both would leave whichever this driver wrote last as the outcome, which is")
	t.Log("a coin flip decided by the order of two if statements.")
}

func TestAPrimaryKeyWithNoNameLetsPostgresDeriveOne(t *testing.T) {
	statements := sql(t, ir.AddPrimaryKey{Table: "legacy", Columns: []string{"id"}})

	if len(statements) != 1 || statements[0] != `ALTER TABLE "legacy" ADD PRIMARY KEY ("id");` {
		t.Errorf("compiled to %v", statements)
	}
}

func TestDroppingAPrimaryKeyWithNoNameIsRefused(t *testing.T) {
	refusal := refusalFor(t, ir.DropPrimaryKey{Table: "legacy"})

	if !strings.Contains(refusal.Reason, "DROP CONSTRAINT") {
		t.Errorf("the refusal %q does not say what PostgreSQL needs instead", refusal.Reason)
		t.Log("PostgreSQL has no name-free form, and the v1 IR leaves the name optional because")
		t.Log("MySQL has no name for a primary key. Guessing <table>_pkey would name a")
		t.Log("constraint the migration never declared.")
	}
}

func TestAForeignKeyOmitsAnActionItWasNotGiven(t *testing.T) {
	statements := sql(t, ir.AddForeignKey{
		Table:             "orders",
		Name:              "fk_orders_user",
		Columns:           []string{"user_id"},
		ReferencesTable:   "users",
		ReferencesColumns: []string{"id"},
		OnDelete:          ir.ActionCascade,
	})

	if strings.Contains(statements[0], "ON UPDATE") {
		t.Errorf("an unset action was rendered: %s", statements[0])
		t.Log("Omitting the clause leaves PostgreSQL's own behavior, which is what the IR means")
		t.Log("by an absent action. Rendering NO ACTION would state a decision nobody made.")
	}

	if !strings.HasSuffix(statements[0], "ON DELETE CASCADE;") {
		t.Errorf("the declared action is missing: %s", statements[0])
	}
}

func TestARawStatementAddressedToAnotherEngineIsRefused(t *testing.T) {
	refusal := refusalFor(t, ir.Raw{Driver: "mysql", SQL: "-- addressed elsewhere"})

	if !strings.Contains(refusal.Reason, "mysql") {
		t.Errorf("the refusal %q does not name the engine it was addressed to", refusal.Reason)
	}

	if refusal.Driver != Name || refusal.Kind != ir.KindRaw {
		t.Errorf("the refusal names %s/%s", refusal.Driver, refusal.Kind)
	}
}

func TestARawStatementForThisEngineIsPassedThroughUntouched(t *testing.T) {
	const verbatim = "CREATE EXTENSION IF NOT EXISTS pgcrypto"

	statements := sql(t, ir.Raw{Driver: Name, SQL: verbatim})

	if len(statements) != 1 || statements[0] != verbatim {
		t.Errorf("compiled to %v, want the SQL exactly as written and nothing appended", statements)
		t.Log("Every other operation ends with a semicolon this driver composes. Raw does not:")
		t.Log("run verbatim is the whole contract, and the author may already have written one.")
	}
}

func TestARawStatementCarryingNoSQLIsRefused(t *testing.T) {
	refusalFor(t, ir.Raw{Driver: Name, SQL: "   "})
}

func TestAViewQueryIsEmbeddedWithoutItsOwnTerminator(t *testing.T) {
	statements := sql(t, ir.CreateView{View: "active", Query: "SELECT id FROM users;  "})

	if statements[0] != `CREATE VIEW "active" AS SELECT id FROM users;` {
		t.Errorf("compiled to %s", statements[0])
		t.Log("A query already ending in a semicolon would otherwise produce two, and pgx sends")
		t.Log("this through the extended protocol, which rejects more than one command.")
	}
}

func TestReplacingAViewSaysSo(t *testing.T) {
	statements := sql(t, ir.CreateView{View: "active", Query: "SELECT 1", OrReplace: true})

	if !strings.HasPrefix(statements[0], "CREATE OR REPLACE VIEW ") {
		t.Errorf("compiled to %s", statements[0])
	}
}

func TestAnEnumColumnIsDeferredToTheSessionWhereverItAppears(t *testing.T) {
	enum := mustType(t, "enum(draft,live)")
	str := mustType(t, "string(16)")
	column := ir.Column{Name: "status", Type: enum}

	ops := []ir.Operation{
		ir.CreateTable{Table: "posts", Columns: []ir.Column{column}},
		ir.AddColumn{Table: "posts", Column: column},
		ir.AlterColumn{Table: "posts", Column: "status", Type: &enum},
		ir.AlterColumn{Table: "posts", Column: "status", Type: &str,
			From: &ir.ColumnState{Type: &enum}},
		ir.DropColumn{Table: "posts", Column: "status", From: &column},
		ir.DropTable{Table: "posts", From: &ir.TableDef{Columns: []ir.Column{column}}},
	}

	for _, op := range ops {
		if _, err := compile(op); !errors.Is(err, driver.ErrNeedsSession) {
			t.Errorf("%s compiled with %v, want it deferred to the session", op.Kind(), err)
		}
	}

	t.Log("An enum is a type this driver owns per column, created, altered and dropped with it,")
	t.Log("which Compile alone cannot do -- so these defer to Expand against the database.")
}

func TestAnArrayOfEnumIsRefusedRatherThanDeferred(t *testing.T) {
	arrayOfEnum := mustType(t, "array(enum(draft,live))")

	refusal := refusalFor(t, ir.AddColumn{Table: "posts",
		Column: ir.Column{Name: "tags", Type: arrayOfEnum, Nullable: true}})

	if !strings.Contains(refusal.Reason, "array of an enum") {
		t.Errorf("the refusal %q does not say an array of an enum is the problem", refusal.Reason)
	}
}

func TestAStoredGeneratedColumnRendersItsExpression(t *testing.T) {
	generated := func(expr string) *ir.Generated {
		return &ir.Generated{Expression: expr, Storage: ir.StorageStored}
	}

	created := sql(t, ir.CreateTable{Table: "users", Columns: []ir.Column{
		{Name: "price", Type: mustType(t, "int32")},
		{Name: "tax", Type: mustType(t, "int32"), Nullable: true, Generated: generated("price / 10")},
	}})

	if len(created) != 1 ||
		created[0] != "CREATE TABLE \"users\" (\n    \"price\" integer NOT NULL,\n    \"tax\" integer GENERATED ALWAYS AS (price / 10) STORED\n);" {
		t.Errorf("create_table compiled to %v", created)
	}

	added := sql(t, ir.AddColumn{Table: "users", Column: ir.Column{
		Name: "tax", Type: mustType(t, "int32"), Nullable: true, Generated: generated("price / 10")}})

	if len(added) != 1 ||
		added[0] != `ALTER TABLE "users" ADD COLUMN "tax" integer GENERATED ALWAYS AS (price / 10) STORED;` {
		t.Errorf("add_column compiled to %v", added)
	}
}

func TestAVirtualGeneratedColumnIsRefusedWhereverItAppears(t *testing.T) {
	virtual := &ir.Generated{Expression: "price / 10", Storage: ir.StorageVirtual}

	refusalFor(t, ir.AddColumn{Table: "users", Column: ir.Column{
		Name: "tax", Type: mustType(t, "int32"), Nullable: true, Generated: virtual}})
	refusalFor(t, ir.CreateTable{Table: "users", Columns: []ir.Column{
		{Name: "price", Type: mustType(t, "int32")},
		{Name: "tax", Type: mustType(t, "int32"), Nullable: true, Generated: virtual}}})

	t.Log("PostgreSQL 16 and 17 compute a generated column on write only; VIRTUAL arrives in 18.")
}

func TestAGenerationExpressionHoldingANulByteIsRefused(t *testing.T) {
	refusalFor(t, ir.AddColumn{Table: "users", Column: ir.Column{
		Name: "tax", Type: mustType(t, "int32"), Nullable: true,
		Generated: &ir.Generated{Expression: "price / 10\x00 anything after", Storage: ir.StorageStored}}})

	t.Log("A generation expression is engine SQL this driver embeds, so a NUL gets add_check's refusal.")
}

func TestAPartialIndexCarriesItsPredicateVerbatim(t *testing.T) {
	statements := sql(t, ir.AddIndex{Table: "users", Name: "idx_live", Columns: []string{"email"},
		Where: "created_at IS NOT NULL"})

	if len(statements) != 1 ||
		statements[0] != `CREATE INDEX "idx_live" ON "users" ("email") WHERE created_at IS NOT NULL;` {
		t.Errorf("compiled to %v", statements)
	}
}

func TestAnExpressionIndexParenthesizesEachExpressionAndQuotesEachColumn(t *testing.T) {
	statements := sql(t, ir.AddIndex{Table: "users", Name: "idx_lower",
		Keys: []ir.IndexKey{{Column: "id"}, {Expression: "lower(email)"}}})

	if len(statements) != 1 ||
		statements[0] != `CREATE INDEX "idx_lower" ON "users" ("id", (lower(email)));` {
		t.Errorf("compiled to %v", statements)
	}
}

func TestAUniquePartialIndexSaysUniqueAndKeepsItsPredicate(t *testing.T) {
	statements := sql(t, ir.AddIndex{Table: "users", Name: "uq_live", Columns: []string{"email"},
		Where: "active", Unique: true})

	if len(statements) != 1 ||
		statements[0] != `CREATE UNIQUE INDEX "uq_live" ON "users" ("email") WHERE active;` {
		t.Errorf("compiled to %v", statements)
	}
}

func TestAUniqueExpressionIndexSaysUniqueOverItsExpression(t *testing.T) {
	statements := sql(t, ir.AddIndex{Table: "users", Name: "uq_lower",
		Keys: []ir.IndexKey{{Expression: "lower(email)"}}, Unique: true})

	if len(statements) != 1 ||
		statements[0] != `CREATE UNIQUE INDEX "uq_lower" ON "users" ((lower(email)));` {
		t.Errorf("compiled to %v", statements)
	}
}

func TestAnIndexPredicateOrExpressionHoldingANulByteIsRefused(t *testing.T) {
	refusalFor(t, ir.AddIndex{Table: "users", Name: "idx", Columns: []string{"email"},
		Where: "active\x00 anything after"})
	refusalFor(t, ir.AddIndex{Table: "users", Name: "idx",
		Keys: []ir.IndexKey{{Expression: "lower(email)\x00 anything after"}}})

	t.Log("The predicate and an expression key are engine SQL this driver embeds without reading,")
	t.Log("so a NUL gets the same refusal add_check's expression does.")
}

func TestAnOverlongIdentifierIsRefusedWhereverItAppears(t *testing.T) {
	tooLong := strings.Repeat("a", maxIdentifier+1)

	ops := []ir.Operation{
		ir.DropTable{Table: tooLong},
		ir.RenameTable{From: "users", To: tooLong},
		ir.AddIndex{Table: "users", Name: tooLong, Columns: []string{"email"}},
		ir.AddIndex{Table: "users", Name: "idx", Columns: []string{tooLong}},
		ir.AddForeignKey{
			Table:             "orders",
			Name:              "fk",
			Columns:           []string{"user_id"},
			ReferencesTable:   tooLong,
			ReferencesColumns: []string{"id"},
		},
		ir.CreateView{View: tooLong, Query: "SELECT 1"},
		ir.DropIndex{Name: tooLong},
	}

	for _, op := range ops {
		refusalFor(t, op)
	}
}

func TestEmbeddedEngineSQLHoldingANulByteIsRefused(t *testing.T) {
	ops := []ir.Operation{
		ir.AddCheck{Table: "orders", Name: "ck", Expression: "total >= 0\x00 anything after this"},
		ir.CreateView{View: "active", Query: "SELECT 1\x00 anything after this"},
		ir.Raw{Driver: Name, SQL: "SELECT 1\x00 anything after this"},
	}

	for _, op := range ops {
		refusalFor(t, op)
	}

	t.Log("These three fields are engine SQL this driver embeds without reading. A NUL in one")
	t.Log("truncates the statement at the wire protocol, so what runs is a prefix of what was")
	t.Log("compiled -- and a golden file would record the whole of it.")
}

func TestAnUnknownOperationFailsRatherThanCompilingToNothing(t *testing.T) {
	if _, err := compile(nil); err == nil {
		t.Error("compiling no operation at all succeeded")
	}
}
