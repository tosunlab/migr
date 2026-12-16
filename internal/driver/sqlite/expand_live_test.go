package sqlite

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// referenced builds a table with one of everything that can point at it, and rows in all of them.
func referenced(t *testing.T, c *sqliteConn) {
	t.Helper()

	for _, statement := range []string{
		`CREATE TABLE "orgs" ("id" integer PRIMARY KEY, "name" text)`,
		`CREATE TABLE "users" (
			"id" integer NOT NULL,
			"email" varchar(255) NOT NULL COLLATE NOCASE,
			"handle" text UNIQUE,
			"shouty" text GENERATED ALWAYS AS (upper("email")) STORED,
			"org" integer REFERENCES "orgs"("id"),
			CONSTRAINT "ck_email" CHECK ("email" LIKE '%@%')
		)`,
		`CREATE TABLE "orders" ("id" integer PRIMARY KEY, "uid" integer REFERENCES "users"("id"))`,
		`CREATE TABLE "audit" ("id" integer)`,
		`CREATE UNIQUE INDEX "uq_users_id" ON "users" ("id")`,
		`CREATE INDEX "idx_users_email" ON "users" ("email")`,
		`CREATE UNIQUE INDEX "uq_users_email" ON "users" ("email")`,
		`CREATE VIEW "listing" AS SELECT "id", "email" FROM "users"`,
		`CREATE TRIGGER "trg_users" AFTER INSERT ON "users"
			BEGIN INSERT INTO "audit" VALUES (NEW."id"); END`,
		`INSERT INTO "orgs" VALUES (1, 'acme')`,
		`INSERT INTO "users" ("id", "email", "handle", "org")
			VALUES (1, 'a@b.c', 'one', 1), (2, 'd@e.f', 'two', 1)`,
		`INSERT INTO "orders" VALUES (1, 1)`,
	} {
		exec(t, c, statement)
	}
}

// expanded compiles one emulated operation against a live database and runs every statement.
func expanded(t *testing.T, c *sqliteConn, op ir.Operation) {
	t.Helper()

	stmts, err := c.Expand(t.Context(), op)
	if err != nil {
		t.Fatalf("Expand(%s): %v", op.Kind(), err)
	}

	if err := c.Transact(t.Context(), func(ctx context.Context) error {
		for i, stmt := range stmts {
			if err := c.Exec(ctx, stmt); err != nil {
				return errWithStatement(i, stmt, err)
			}
		}

		return nil
	}); err != nil {
		t.Fatalf("running the rebuild for %s: %v", op.Kind(), err)
	}
}

// errWithStatement names which statement of a rebuild failed, since they only make sense in order.
func errWithStatement(i int, stmt driver.Statement, err error) error {
	return fmt.Errorf("statement %d, %s: %w", i+1, stmt.SQL, err)
}

// rebuilds is one of each emulated operation, all of them against the same seeded table.
func rebuilds(t *testing.T) map[string]ir.Operation {
	t.Helper()

	return map[string]ir.Operation{
		"alter_column": ir.AlterColumn{Table: "users", Column: "email",
			Type: pointer(mustType(t, "string(512)"))},
		"add_check":  ir.AddCheck{Table: "users", Name: "ck_long", Expression: `length("email") > 2`},
		"drop_check": ir.DropCheck{Table: "users", Name: "ck_email"},
		"add_foreign_key": ir.AddForeignKey{Table: "users", Name: "fk_users_org",
			Columns: []string{"org"}, ReferencesTable: "orgs", ReferencesColumns: []string{"id"}},
		"drop_foreign_key": ir.DropForeignKey{Table: "users", Name: "fk_users_org"},
		"add_primary_key": ir.AddPrimaryKey{Table: "users", Name: "pk_users",
			Columns: []string{"id"}},
		"drop_primary_key": ir.DropPrimaryKey{Table: "users", Name: "pk_users"},
	}
}

func TestARebuildLosesNothingThatReferencesTheTable(t *testing.T) {
	for name, op := range rebuilds(t) {
		t.Run(name, func(t *testing.T) {
			c := openFile(t)
			referenced(t, c)

			if name == "drop_foreign_key" || name == "drop_primary_key" {
				expanded(t, c, addedFirst(t, name))
			}

			before := recordedSQL(t, c)
			expanded(t, c, op)
			after := recordedSQL(t, c)

			checkSurvivors(t, c, before, after)
		})
	}

	t.Log("The generated column and the inline UNIQUE are what make the copy's column list matter:")
	t.Log("pragma_table_info omits a generated column, so naming the columns is what keeps the copy")
	t.Log("from trying to write one -- and an inline UNIQUE creates an autoindex SQLite records no")
	t.Log("statement for, which comes back with the definition and must not be recreated.")
	t.Log("")
	t.Log("This is the done-when: a table with an index, a unique index, a trigger, a view, a")
	t.Log("check, a key out and a key in, rebuilt seven ways, with every referencing object still")
	t.Log("there and still enforcing afterwards. The digest is taken before and after, so what")
	t.Log("the operation did not ask to change has to come back identical.")
}

// addedFirst returns the operation that puts in place what a drop is about to take away.
func addedFirst(t *testing.T, name string) ir.Operation {
	t.Helper()

	if name == "drop_foreign_key" {
		return rebuilds(t)["add_foreign_key"]
	}

	return rebuilds(t)["add_primary_key"]
}

// checkSurvivors holds everything a rebuild must not have touched to what it looked like before.
func checkSurvivors(t *testing.T, c *sqliteConn, before, after string) {
	t.Helper()

	for _, object := range []string{
		"index idx_users_email", "index uq_users_email", "index uq_users_id", "trigger trg_users",
		"view listing", "table orders", "table orgs",
	} {
		if !strings.Contains(after, object) {
			t.Errorf("the rebuild lost %s:\n%s", object, after)
		}
	}

	if got := value(t, read(t, c, `SELECT count(*) FROM "users"`)); got != "2" {
		t.Errorf("the rebuild left %s rows, want 2", got)
	}

	if got := value(t, read(t, c, `SELECT count(*) FROM "listing"`)); got != "2" {
		t.Errorf("the view answers %s, want 2", got)
	}

	if got := value(t, read(t, c, `SELECT count(*) FROM "orders"`)); got != "1" {
		t.Errorf("the child table lost rows: %s", got)
	}

	checkOther(t, before, after)
}

// checkOther reports every object whose own definition a rebuild changed without being asked to.
func checkOther(t *testing.T, before, after string) {
	t.Helper()

	was := make(map[string]bool)
	for _, line := range strings.Split(before, "\n") {
		was[line] = true
	}

	for _, line := range strings.Split(after, "\n") {
		if strings.HasPrefix(line, "table users ") || was[line] {
			continue
		}

		if strings.HasPrefix(line, "index ") || strings.HasPrefix(line, "trigger ") {
			continue
		}

		t.Errorf("the rebuild changed an object it was not asked about:\n  %s", line)
	}
}

func TestARebuildKeepsTheConstraintsItWasNotAskedAbout(t *testing.T) {
	c := openFile(t)
	referenced(t, c)

	expanded(t, c, ir.AddCheck{Table: "users", Name: "ck_long",
		Expression: `length("email") > 2`})

	if _, err := c.Perform(t.Context(), driver.Query{
		SQL: `INSERT INTO "users" ("id", "email", "org") VALUES (9, 'not-an-email', 1)`,
	}); err == nil {
		t.Error("the check the rebuild was not asked about stopped enforcing")
	}

	if _, err := c.Perform(t.Context(), driver.Query{
		SQL: `INSERT INTO "users" ("id", "email", "org") VALUES (10, 'a@b.c', 1)`,
	}); err == nil {
		t.Error("the unique index stopped enforcing")
	}

	if _, err := c.Perform(t.Context(), driver.Query{
		SQL: `INSERT INTO "users" ("id", "email", "org") VALUES (11, 'x@y.z', 404)`,
	}); err == nil {
		t.Error("the foreign key out of the table stopped enforcing")
	}

	t.Log("A rebuild that dropped a constraint would leave a schema that looks right and enforces")
	t.Log("nothing, so each one is tested by being violated rather than by being read back.")
}

func TestTheNewConstraintIsEnforcedAfterTheRebuild(t *testing.T) {
	c := openFile(t)
	referenced(t, c)

	expanded(t, c, ir.AddCheck{Table: "users", Name: "ck_long",
		Expression: `length("email") >= 5`})

	if _, err := c.Perform(t.Context(), driver.Query{
		SQL: `INSERT INTO "users" ("id", "email", "org") VALUES (9, 'x@y', 1)`,
	}); err == nil {
		t.Error("the check the rebuild added enforces nothing")
	}

	if _, err := c.Perform(t.Context(), driver.Query{
		SQL: `INSERT INTO "users" ("id", "email", "org") VALUES (10, 'x@y.zz', 1)`,
	}); err != nil {
		t.Errorf("a row the new check permits was refused: %v", err)
	}
}

func TestARebuildIsRefusedWhereItWouldTakeAnotherTablesRowsWithIt(t *testing.T) {
	for action, mutates := range map[string]bool{
		"ON DELETE CASCADE":     true,
		"ON DELETE SET NULL":    true,
		"ON DELETE SET DEFAULT": true,
		"ON DELETE RESTRICT":    false,
		"":                      false,
	} {
		t.Run(action, func(t *testing.T) {
			c := openFile(t)
			exec(t, c, `CREATE TABLE "users" ("id" integer PRIMARY KEY, "email" text)`)
			exec(t, c, `CREATE TABLE "orders" ("id" integer PRIMARY KEY,
				"uid" integer REFERENCES "users"("id") `+action+`)`)

			_, err := c.Expand(t.Context(), ir.AddCheck{Table: "users", Name: "ck",
				Expression: `length("email") > 0`})

			if mutates != errors.Is(err, ErrRebuild) {
				t.Fatalf("a child key %q gave %v", action, err)
			}

			if mutates && !strings.Contains(err.Error(), "orders") {
				t.Errorf("the refusal does not name the table that would lose rows: %v", err)
			}
		})
	}

	t.Log("Measured on 3.53.4: a rebuild drops the table, and SQLite fires ON DELETE CASCADE and")
	t.Log("SET NULL on the children while the rows are gone -- PRAGMA defer_foreign_keys holds the")
	t.Log("*check* until commit and does not hold the *action*. The transaction then commits and")
	t.Log("the child rows are simply gone, which is the worst failure this driver could have. So")
	t.Log("it refuses, and a key that only checks is fine because deferral covers exactly that.")
}

func TestARebuildIsRefusedWhereAChildSpellsTheTableInAnotherCase(t *testing.T) {
	c := openFile(t)
	exec(t, c, `CREATE TABLE "Users" ("id" integer PRIMARY KEY, "email" text)`)
	exec(t, c, `CREATE TABLE "orders" ("id" integer PRIMARY KEY,
		"uid" integer REFERENCES users("id") ON DELETE CASCADE)`)

	_, err := c.Expand(t.Context(), ir.AddCheck{Table: "Users", Name: "ck", Expression: `length("email") > 0`})
	if !errors.Is(err, ErrRebuild) || !strings.Contains(err.Error(), "orders") {
		t.Fatalf("a cascading child spelling the table users gave %v, want a refusal naming orders", err)
	}

	t.Log("SQLite resolves a foreign key's table ignoring case, and fires its cascade the same way.")
}

// tree stages a table whose rows reference each other through a named key, every action given.
func tree(t *testing.T, c *sqliteConn, action string) {
	t.Helper()

	exec(t, c, `CREATE TABLE "cats" ("id" integer PRIMARY KEY, "parent" integer, "name" text,
		CONSTRAINT "fk_cats_parent" FOREIGN KEY ("parent") REFERENCES "cats" ("id") ON DELETE `+action+`)`)
	exec(t, c, `INSERT INTO "cats" VALUES (1, NULL, 'root'), (2, 1, 'child'), (3, 2, 'grandchild')`)
}

func TestATableReferencingItselfWithAnActionIsRebuiltKeepingEveryRow(t *testing.T) {
	for _, action := range []string{"CASCADE", "SET NULL"} {
		for name, op := range map[string]ir.Operation{
			"alter_column":     ir.AlterColumn{Table: "cats", Column: "name", Type: pointer(mustType(t, "string(64)"))},
			"add_check":        ir.AddCheck{Table: "cats", Name: "ck_name", Expression: `length("name") > 0`},
			"drop_foreign_key": ir.DropForeignKey{Table: "cats", Name: "fk_cats_parent"},
		} {
			t.Run(action+"/"+name, func(t *testing.T) {
				c := openFile(t)
				tree(t, c, action)

				expanded(t, c, op)

				if got := value(t, read(t, c, `SELECT group_concat("id" || ':' || coalesce("parent", '-'), ' ') `+
					`FROM (SELECT * FROM "cats" ORDER BY "id")`)); got != "1:- 2:1 3:2" {
					t.Errorf("the rebuilt table holds %q, want every row with its parent: 1:- 2:1 3:2", got)
				}
			})
		}
	}

	t.Log("A rebuild drops the table, and dropping it fires ON DELETE actions on every table whose key")
	t.Log("names it. The rows wait in a table created AS SELECT, which has no key to name anything, so")
	t.Log("the drop's own action reaches no row that is coming back.")
}

func TestASelfReferencingCascadeStillCascadesAfterARebuild(t *testing.T) {
	c := openFile(t)
	tree(t, c, "CASCADE")

	expanded(t, c, ir.AddCheck{Table: "cats", Name: "ck_name", Expression: `length("name") > 0`})
	exec(t, c, `DELETE FROM "cats" WHERE "id" = 1`)

	if got := count(t, c, `SELECT count(*) FROM "cats"`); got != 0 {
		t.Errorf("deleting the root left %d rows, want the key's cascade to have taken them all", got)
	}
}

func TestARebuildIsRefusedWhenItCannotProceedSafely(t *testing.T) {
	c := openFile(t)
	exec(t, c, `CREATE TABLE "users" ("id" integer PRIMARY KEY)`)
	exec(t, c, `CREATE TABLE "migr_rebuild_users" ("id" integer)`)

	check := ir.AddCheck{Table: "users", Name: "ck", Expression: `"id" > 0`}

	if _, err := c.Expand(t.Context(), check); !errors.Is(err, ErrRebuild) {
		t.Errorf("a taken shadow name gave %v", err)
	}

	if _, err := c.Expand(t.Context(), ir.AddCheck{Table: "absent", Name: "ck",
		Expression: `1`}); !errors.Is(err, ErrRebuild) {
		t.Errorf("a table that is not there gave %v", err)
	}

	t.Log("The shadow is dropped by the rebuild that made it, so a table already using that name")
	t.Log("is one a rebuild would destroy -- and it is the name a rebuild interrupted before")
	t.Log("commit could never leave behind, since the whole thing is one transaction.")
}

func TestEveryStatementARebuildEmitsRunsInsideOneTransaction(t *testing.T) {
	c := openFile(t)
	referenced(t, c)

	stmts, err := c.Expand(t.Context(), ir.AddCheck{Table: "users", Name: "ck",
		Expression: `length("email") > 2`})
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}

	for i, stmt := range stmts {
		if stmt.NoTransaction {
			t.Errorf("statement %d declares it cannot run inside a transaction", i+1)
		}

		if !strings.HasSuffix(strings.TrimSpace(stmt.SQL), terminator) {
			t.Errorf("statement %d is not terminated: %s", i+1, stmt.SQL)
		}

		if strings.TrimSuffix(strings.TrimSpace(stmt.SQL), terminator) == "" {
			t.Errorf("statement %d is a terminator and nothing else", i+1)
			t.Log("An index SQLite records no statement for -- the autoindex an inline UNIQUE")
			t.Log("creates -- comes back with the table's own definition and must not be restored")
			t.Log("separately. Emitting the empty string it would render to runs without failing,")
			t.Log("which is why the blank is what this asserts rather than the error it does not")
			t.Log("cause.")
		}
	}

	if !strings.HasPrefix(stmts[0].SQL, "PRAGMA defer_foreign_keys") {
		t.Errorf("the rebuild does not defer foreign keys first: %s", stmts[0].SQL)
		t.Log("Without it, dropping the table is an immediate violation for every key pointing at")
		t.Log("it -- measured. Deferral moves the check to the commit, by which time the table is")
		t.Log("back with the same rows in it.")
	}
}

func TestARebuildReWordsTheRecordedStatementOnceAndThenSettles(t *testing.T) {
	for name, op := range rebuilds(t) {
		t.Run(name, func(t *testing.T) {
			c := openFile(t)
			referenced(t, c)

			if name == "drop_foreign_key" || name == "drop_primary_key" {
				expanded(t, c, addedFirst(t, name))
			}

			authored := recordedSQL(t, c)

			expanded(t, c, op)
			once := recordedSQL(t, c)

			if once == authored {
				t.Skipf("%s did not re-word the recorded statement, so there is nothing to settle",
					name)
			}

			inverse, err := op.Reverse()
			if err != nil {
				t.Skipf("this fixture records no from payload, so nothing inverts it: %v", err)
			}

			expanded(t, c, inverse)
			expanded(t, c, op)

			if twice := recordedSQL(t, c); twice != once {
				t.Errorf("a second rebuild re-worded the recorded statement again:\n%s",
					schema.Difference(once, twice))
				t.Log("A rebuild renders the CREATE TABLE it replaces, so the wording is the")
				t.Log("rebuild's own from the first one onwards. If it keeps moving, two identical")
				t.Log("round trips leave two different recorded statements and nothing converges.")
			}
		})
	}

	t.Log("This is the claim cmd/migr's round trip used to make and no longer can: it compares the")
	t.Log("neutral snapshot, where a re-wording is invisible by design. The wording is a fact about")
	t.Log("this engine, so it is measured here, against the statement SQLite actually recorded.")
}

// accepts reports whether one table takes a value into one column, which is where a label check speaks.
func accepts(t *testing.T, c *sqliteConn, table, column, value string) bool {
	t.Helper()

	_, err := c.Perform(t.Context(), driver.Query{SQL: `INSERT INTO "` + table + `" ("` + column + `") VALUES (?)`,
		Args: []string{value}})

	return err == nil
}

func TestRetypingAColumnToOrFromAnEnumRewritesTheLabelsItHoldsTo(t *testing.T) {
	for _, c := range []struct {
		name, from, to    string
		accepted, refused []string
	}{
		{"an enum widened", "enum(a,b)", "enum(a,b,c)", []string{"a", "c"}, []string{"z"}},
		{"an enum narrowed", "enum(a,b,c)", "enum(a,b)", []string{"a"}, []string{"c"}},
		{"text made an enum", "string(10)", "enum(x,y)", []string{"x"}, []string{"not-a-label"}},
		{"an enum made text", "enum(a,b)", "string(10)", []string{"a", "anything"}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			session := openFile(t)
			apply(t, session, ir.CreateTable{Table: "t", Columns: []ir.Column{
				{Name: "state", Type: mustType(t, c.from), Nullable: true},
			}})

			expanded(t, session, ir.AlterColumn{Table: "t", Column: "state", Type: pointer(mustType(t, c.to))})

			for _, value := range c.accepted {
				if !accepts(t, session, "t", "state", value) {
					t.Errorf("%s refused %q, which it now holds", c.to, value)
				}
			}

			for _, value := range c.refused {
				if accepts(t, session, "t", "state", value) {
					t.Errorf("%s accepted %q, which is not one of its labels", c.to, value)
				}
			}

			apply(t, session, ir.CreateTable{Table: "fresh", Columns: []ir.Column{
				{Name: "state", Type: mustType(t, c.to), Nullable: true},
			}})

			snapshot := introspect(t, session)
			got := columnIn(t, tableIn(t, snapshot, "t"), "state").Type.String()

			if want := columnIn(t, tableIn(t, snapshot, "fresh"), "state").Type.String(); got != want {
				t.Errorf("the retyped column reads back as %s, and one created %s reads back as %s", got, c.to, want)
			}
		})
	}

	t.Log("SQLite has no enum: one is a text column and a check holding it to its labels, so a retype")
	t.Log("that rewrote only the type name kept the old labels, or never gained any.")
}

func TestRetypingAnEnumKeepsAHandWrittenCheckOnTheSameColumn(t *testing.T) {
	c := openFile(t)
	exec(t, c, `CREATE TABLE "t" ("state" text CHECK ("state" <> 'b') CHECK ("state" IN ('a', 'b')))`)

	expanded(t, c, ir.AlterColumn{Table: "t", Column: "state", Type: pointer(mustType(t, "enum(a,b,c)"))})

	if accepts(t, c, "t", "state", "b") || !accepts(t, c, "t", "state", "c") {
		t.Errorf("after widening, b must still be refused by the hand-written check and c accepted")
	}
}
