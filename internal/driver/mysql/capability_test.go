package mysql

import (
	"errors"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/capability"
	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/driver/drivertest"
	"github.com/tosunlab/migr/internal/ir"
)

func TestAnIdentityRefusalAgreesBetweenCompileAndTheVerdict(t *testing.T) {
	set := declaredFor(t, serverVersion{variant: MySQL, major: 8, minor: 0, patch: 46})

	for name, op := range map[string]ir.Operation{
		"an always identity": ir.CreateTable{Table: "tickets", Columns: []ir.Column{
			{Name: "id", Type: *typePointer(t, "int64"), Identity: ir.IdentityAlways},
		}, PrimaryKey: []string{"id"}},
		"a second identity": ir.CreateTable{Table: "tickets", Columns: []ir.Column{
			{Name: "id", Type: *typePointer(t, "int64"), Identity: ir.IdentityByDefault},
			{Name: "code", Type: *typePointer(t, "int64"), Identity: ir.IdentityByDefault},
		}, PrimaryKey: []string{"id", "code"}},
		"an identity not leading the key": ir.CreateTable{Table: "tickets", Columns: []ir.Column{
			{Name: "code", Type: *typePointer(t, "string(10)")},
			{Name: "id", Type: *typePointer(t, "int64"), Identity: ir.IdentityByDefault},
		}, PrimaryKey: []string{"code", "id"}},
		"an added identity": ir.AddColumn{Table: "users", Column: ir.Column{
			Name: "number", Type: *typePointer(t, "int64"), Identity: ir.IdentityByDefault}},
	} {
		t.Run(name, func(t *testing.T) {
			verdict := set.Resolve(op)

			if verdict.Support() != capability.SupportUnsupported {
				t.Fatalf("the verdict is not a refusal: %v", verdict.Support())
			}

			_, err := compile(op)

			var refusal *driver.UnsupportedError
			if !errors.As(err, &refusal) {
				t.Fatalf("compile did not refuse: %v", err)
			}

			if verdict.Reason() != refusal.Reason {
				t.Errorf("the verdict and the compiler disagree:\nverdict: %s\ncompile: %s",
					verdict.Reason(), refusal.Reason)
			}
		})
	}

	t.Log("A refusal the verdict reports and the compiler would give must be the same words, or plan")
	t.Log("and apply tell an operator two different stories about the same identity column.")
}

func TestAByDefaultIdentityTableIsDeclaredNative(t *testing.T) {
	set := declaredFor(t, serverVersion{variant: MySQL, major: 8, minor: 0, patch: 46})

	op := ir.CreateTable{Table: "tickets", Columns: []ir.Column{
		{Name: "id", Type: *typePointer(t, "int64"), Identity: ir.IdentityByDefault},
		{Name: "title", Type: *typePointer(t, "string(255)")},
	}, PrimaryKey: []string{"id"}}

	if !set.Resolve(op).Allowed() {
		t.Error("a BY DEFAULT identity table that leads its key is refused")
	}
}

// declaredFor builds the capability set Open would build for one server, with no server present.
func declaredFor(t *testing.T, version serverVersion) capability.Set {
	t.Helper()

	return declaredSet(t, serverFacts{version: version})
}

func TestThisEngineDeclaresThatAFailedMigrationLeavesTheSchemaChanged(t *testing.T) {
	set := declaredFor(t, serverVersion{variant: MySQL, major: 8, minor: 0, patch: 46})

	if set.TransactionalDDL() {
		t.Error("this driver declares transactional DDL, and MySQL commits on every DDL statement")
	}

	t.Log("Measured rather than cited: a row inserted inside a transaction survived the ROLLBACK")
	t.Log("because the CREATE TABLE after it had already committed, on both servers. host.info and")
	t.Log("engine.DirtyError both carry this flag, so it is wrong from this commit or right from it.")
}

func TestEveryOperationIsDeclaredForEveryVersionThisDriverAccepts(t *testing.T) {
	for _, version := range []serverVersion{
		{variant: MySQL, major: 8, minor: 0, patch: 12},
		{variant: MySQL, major: 8, minor: 0, patch: 46},
		{variant: MariaDB, major: 10, minor: 5},
	} {
		set := declaredFor(t, version)

		for _, op := range operationsFor(t) {
			verdict := set.Resolve(op)
			if verdict.Reason() == "" && !verdict.Allowed() {
				t.Errorf("%s on %s is refused with no reason", op.Kind(), version)
			}
		}
	}
}

// operationsFor returns one operation per kind, which is what a declaration must cover.
func operationsFor(t *testing.T) ir.Operations {
	t.Helper()

	return drivertest.Operations(Name)
}

func TestTheColumnChangeIsDeclaredEmulatedAndNamesItsStrategy(t *testing.T) {
	set := declaredFor(t, serverVersion{variant: MySQL, major: 8, minor: 0, patch: 46})

	verdict := set.Resolve(ir.AlterColumn{Table: "users", Column: "email",
		Type: typePointer(t, "string(512)")})

	if verdict.Support() != capability.SupportEmulated {
		t.Fatalf("a column retype is declared %q, and Compile asks for a session", verdict)
	}

	if verdict.Strategy() != redefineStrategy {
		t.Errorf("the strategy is %q, want %q", verdict.Strategy(), redefineStrategy)
	}

	if !verdict.Allowed() {
		t.Error("an emulated operation is not allowed, so nothing would run it")
	}

	t.Log("The declaration and the compiler are one statement of one fact, which the conformance suite")
	t.Log("asserts as a biconditional. migr plan prints the strategy, because a capability is never")
	t.Log("silently degraded.")
}

func TestDroppingADefaultIsNativeWhereTheRestOfTheSameKindIsEmulated(t *testing.T) {
	set := declaredFor(t, serverVersion{variant: MySQL, major: 8, minor: 0, patch: 46})

	dropped := set.Resolve(ir.AlterColumn{Table: "users", Column: "n", DropDefault: true})
	if dropped.Support() != capability.SupportNative {
		t.Errorf("dropping a default is declared %q, and it compiles with no database", dropped)
	}

	retyped := set.Resolve(ir.AlterColumn{Table: "users", Column: "n",
		Type: typePointer(t, "int64")})
	if retyped.Support() != capability.SupportEmulated {
		t.Errorf("a retype is declared %q", retyped)
	}

	t.Log("One ir.Kind, two verdicts by payload. This is the case where a Rule receiving the whole")
	t.Log("operation is load-bearing rather than merely available -- a map from kind to verdict could")
	t.Log("not express it, and would have to call the whole kind emulated.")
}

func TestACheckConstraintIsRefusedOnAServerThatWouldAcceptAndDiscardIt(t *testing.T) {
	op := ir.AddCheck{Table: "orders", Name: "ck", Expression: "total >= 0"}

	for _, version := range []serverVersion{
		{variant: MySQL, major: 8, minor: 0},
		{variant: MySQL, major: 8, minor: 0, patch: 15},
	} {
		verdict := declaredFor(t, version).Resolve(op)
		if verdict.Allowed() {
			t.Errorf("%s accepts a check constraint, and below 8.0.16 MySQL discards it", version)
		}

		if !strings.Contains(verdict.Reason(), "8.0.16") {
			t.Errorf("the refusal does not name the release: %s", verdict.Reason())
		}
	}

	for _, version := range []serverVersion{
		{variant: MySQL, major: 8, minor: 0, patch: 16},
		{variant: MySQL, major: 8, minor: 4},
		{variant: MariaDB, major: 10, minor: 5},
		{variant: MariaDB, major: 11, minor: 4, patch: 13},
	} {
		if !declaredFor(t, version).Resolve(op).Allowed() {
			t.Errorf("%s refuses a check constraint", version)
		}
	}

	t.Log("Below 8.0.16 MySQL parses a CHECK and does not enforce it, so the migration reports success")
	t.Log("and the constraint does not exist. That is worse than refusing, and it is the one case where")
	t.Log("a compiled statement is valid SQL the server silently discards. MariaDB has enforced them")
	t.Log("since 10.2.1, below this driver's floor.")
}

func TestDroppingACheckIsGatedOnTheOneSpellingBothVariantsHave(t *testing.T) {
	op := ir.DropCheck{Table: "orders", Name: "ck"}

	for _, version := range []serverVersion{
		{variant: MySQL, major: 8, minor: 0, patch: 16},
		{variant: MySQL, major: 8, minor: 0, patch: 18},
	} {
		verdict := declaredFor(t, version).Resolve(op)
		if verdict.Allowed() {
			t.Errorf("%s accepts DROP CONSTRAINT, which MySQL gained in 8.0.19", version)
		}

		if !strings.Contains(verdict.Reason(), "8.0.19") {
			t.Errorf("the refusal does not name the release: %s", verdict.Reason())
		}
	}

	for _, version := range []serverVersion{
		{variant: MySQL, major: 8, minor: 0, patch: 19},
		{variant: MariaDB, major: 10, minor: 5},
	} {
		if !declaredFor(t, version).Resolve(op).Allowed() {
			t.Errorf("%s refuses to drop a check", version)
		}
	}

	t.Log("DROP CHECK is error 1064 on MariaDB 11.4.13 -- measured -- so it is not portable, and a pure")
	t.Log("Compile cannot choose a spelling by variant. One spelling is emitted and the three releases")
	t.Log("that enforce a check without being able to drop one that way are refused. A migration can")
	t.Log("add a check on 8.0.16 and not undo it there, which is stated rather than hidden.")
}

func TestAnExpressionIndexIsEmulatedOnMySQLAndRefusedOnMariaDB(t *testing.T) {
	op := ir.AddIndex{Table: "users", Name: "ix_lower",
		Keys: []ir.IndexKey{{Column: "id"}, {Expression: "lower(email)"}}}

	mysql := declaredFor(t, serverVersion{variant: MySQL, major: 8, minor: 0, patch: 46}).Resolve(op)
	if mysql.Support() != capability.SupportEmulated {
		t.Errorf("MySQL 8.0.46 declares a functional index %q, want emulated", mysql.Support())
	}

	if !strings.Contains(mysql.Strategy(), "functional index") {
		t.Errorf("the strategy does not name the functional index: %q", mysql.Strategy())
	}

	maria := declaredFor(t, serverVersion{variant: MariaDB, major: 11, minor: 4, patch: 13}).
		Resolve(op)
	if maria.Allowed() {
		t.Error("MariaDB 11.4 accepts a functional index, which it has no form of")
	}

	if !strings.Contains(maria.Reason(), "generated column") {
		t.Errorf("the refusal does not say how MariaDB would have to index an expression: %q",
			maria.Reason())
	}
}

func TestAFunctionalIndexIsRefusedBelowTheReleaseThatBuildsOne(t *testing.T) {
	op := ir.AddIndex{Table: "users", Name: "ix_lower",
		Keys: []ir.IndexKey{{Expression: "lower(email)"}}, Unique: true}

	old := declaredFor(t, serverVersion{variant: MySQL, major: 8, minor: 0, patch: 12}).Resolve(op)
	if old.Allowed() {
		t.Error("MySQL 8.0.12 accepts a functional index, which arrived in 8.0.13")
	}

	if !strings.Contains(old.Reason(), "8.0.13") {
		t.Errorf("the refusal does not name the release: %q", old.Reason())
	}

	if !declaredFor(t, serverVersion{variant: MySQL, major: 8, minor: 0, patch: 13}).
		Resolve(op).Allowed() {
		t.Error("MySQL 8.0.13 refuses a functional index, which is the release that gained one")
	}
}

func TestAGeneratedColumnDeclaredNotNullIsRefusedOnMariaDBAlone(t *testing.T) {
	notNull := ir.AddColumn{Table: "users", Column: ir.Column{Name: "g",
		Type:      mustType(t, "string(64)"),
		Generated: &ir.Generated{Expression: "lower(email)", Storage: ir.StorageVirtual}}}

	maria := declaredFor(t, serverVersion{variant: MariaDB, major: 11, minor: 4, patch: 13}).
		Resolve(notNull)
	if maria.Allowed() {
		t.Error("MariaDB accepts a NOT NULL generated column, which it refuses as a syntax error")
	}

	if !strings.Contains(maria.Reason(), "1064") {
		t.Errorf("the refusal does not name the error: %q", maria.Reason())
	}

	if !declaredFor(t, serverVersion{variant: MySQL, major: 8, minor: 0, patch: 46}).
		Resolve(notNull).Allowed() {
		t.Error("MySQL refuses a NOT NULL generated column, which it accepts")
	}

	nullable := notNull
	nullable.Column.Nullable = true

	if !declaredFor(t, serverVersion{variant: MariaDB, major: 11, minor: 4, patch: 13}).
		Resolve(nullable).Allowed() {
		t.Error("MariaDB refuses a nullable generated column, which it builds")
	}
}

func TestAPartialIndexIsRefusedOnBothServers(t *testing.T) {
	op := ir.AddIndex{Table: "users", Name: "ix", Columns: []string{"email"},
		Where: "created_at IS NOT NULL"}

	for _, version := range []serverVersion{
		{variant: MySQL, major: 8, minor: 0, patch: 46},
		{variant: MariaDB, major: 11, minor: 4, patch: 13},
	} {
		verdict := declaredFor(t, version).Resolve(op)
		if verdict.Allowed() {
			t.Errorf("%s accepts a partial index, which neither server has", version)
		}

		if !strings.Contains(verdict.Reason(), "partial index") {
			t.Errorf("the refusal does not name the shape: %q", verdict.Reason())
		}
	}
}

func TestRenamingAColumnIsRefusedOnTheTwoMariaDBReleasesWithoutIt(t *testing.T) {
	op := ir.RenameColumn{Table: "users", From: "e", To: "email"}

	for _, version := range []serverVersion{
		{variant: MariaDB, major: 10, minor: 5},
		{variant: MariaDB, major: 10, minor: 5, patch: 1},
	} {
		verdict := declaredFor(t, version).Resolve(op)
		if verdict.Allowed() {
			t.Errorf("%s accepts RENAME COLUMN, which MariaDB gained in 10.5.2", version)
		}

		if !strings.Contains(verdict.Reason(), "10.5.2") {
			t.Errorf("the refusal does not name the release: %s", verdict.Reason())
		}
	}

	for _, version := range []serverVersion{
		{variant: MariaDB, major: 10, minor: 5, patch: 2},
		{variant: MariaDB, major: 11, minor: 4, patch: 13},
		{variant: MySQL, major: 8, minor: 0},
	} {
		if !declaredFor(t, version).Resolve(op).Allowed() {
			t.Errorf("%s refuses to rename a column", version)
		}
	}

	t.Log("MySQL has had RENAME COLUMN since 8.0, which is this driver's floor, so the gate is")
	t.Log("MariaDB's alone -- the mirror of the expression-default one. Below 10.5.2 a rename is")
	t.Log("CHANGE COLUMN, which restates the whole definition and would make renaming a column an")
	t.Log("operation compiled against the database rather than by Compile.")
}

func TestAColumnAddedWithAnExpressionDefaultIsGatedLikeOneDeclaredInline(t *testing.T) {
	op := ir.AddColumn{Table: "posts", Column: ir.Column{Name: "body",
		Type: mustType(t, "text"), Default: &ir.Default{Literal: literal("x")}}}

	if declaredFor(t, serverVersion{variant: MySQL, major: 8, minor: 0, patch: 12}).
		Resolve(op).Allowed() {
		t.Error("add_column with a text default is allowed on 8.0.12, where it has no spelling")
	}

	if !declaredFor(t, serverVersion{variant: MySQL, major: 8, minor: 0, patch: 46}).
		Resolve(op).Allowed() {
		t.Error("add_column with a text default is refused on 8.0.46")
	}

	t.Log("The same clause reaches the server through ADD COLUMN as through CREATE TABLE, so gating")
	t.Log("only the second would let the first past on a server with no syntax for it.")
}

func TestAnExpressionDefaultIsRefusedOnAServerTooOldToHaveThem(t *testing.T) {
	op := ir.CreateTable{Table: "users", Columns: []ir.Column{
		{Name: "id", Type: mustType(t, "uuid"), Default: &ir.Default{Function: ir.FuncUUID}},
	}}

	old := declaredFor(t, serverVersion{variant: MySQL, major: 8, minor: 0, patch: 12})

	verdict := old.Resolve(op)
	if verdict.Allowed() {
		t.Fatal("MySQL 8.0.12 accepts a parenthesised expression default, and it gained them in 8.0.13")
	}

	for _, part := range []string{"8.0.13", "id"} {
		if !strings.Contains(verdict.Reason(), part) {
			t.Errorf("the refusal does not name %q: %s", part, verdict.Reason())
		}
	}

	for _, version := range []serverVersion{
		{variant: MySQL, major: 8, minor: 0, patch: 13},
		{variant: MySQL, major: 8, minor: 4},
		{variant: MariaDB, major: 10, minor: 5},
	} {
		if !declaredFor(t, version).Resolve(op).Allowed() {
			t.Errorf("%s refuses an expression default", version)
		}
	}

	t.Log("This is the version-dependent verdict invariant #13 asks for, and it is resolved from the")
	t.Log("server rather than assumed: below 8.0.13 there is no spelling of a uuid() default MySQL")
	t.Log("accepts at all, bare or parenthesised. MariaDB has had them since 10.2, below this")
	t.Log("driver's floor, so the gate is MySQL's alone.")
}

func TestALiteralDefaultOnATextColumnIsGatedTheSameWay(t *testing.T) {
	op := ir.CreateTable{Table: "posts", Columns: []ir.Column{
		{Name: "body", Type: mustType(t, "text"), Default: &ir.Default{Literal: literal("x")}},
	}}

	if declaredFor(t, serverVersion{variant: MySQL, major: 8, minor: 0, patch: 12}).
		Resolve(op).Allowed() {
		t.Error("a text column's literal default is allowed on 8.0.12, where it has no spelling")
	}

	if !declaredFor(t, serverVersion{variant: MySQL, major: 8, minor: 0, patch: 46}).
		Resolve(op).Allowed() {
		t.Error("a text column's literal default is refused on 8.0.46")
	}

	t.Log("MySQL takes no bare literal default on a text, blob or json column -- error 1101 -- so")
	t.Log("the parenthesised form is the only one, which makes it an expression default too.")
}

func TestAnOrdinaryColumnIsNotGatedOnTheExpressionDefaultRelease(t *testing.T) {
	op := ir.CreateTable{Table: "users", Columns: []ir.Column{
		{Name: "email", Type: mustType(t, "string(255)"),
			Default: &ir.Default{Literal: literal("x")}},
		{Name: "at", Type: mustType(t, "timestamptz"),
			Default: &ir.Default{Function: ir.FuncCurrentTimestamp}},
	}}

	if !declaredFor(t, serverVersion{variant: MySQL, major: 8, minor: 0}).Resolve(op).Allowed() {
		t.Error("a bare literal and a CURRENT_TIMESTAMP default are gated on 8.0.13, and neither is")
	}
}

func TestRawIsTheOnlyAllowedOperationLeftWithNoLockVerdict(t *testing.T) {
	set := declaredFor(t, serverVersion{variant: MySQL, major: 8, minor: 0, patch: 46})

	for _, op := range operationsFor(t) {
		verdict := set.Resolve(op)
		if !verdict.Allowed() {
			continue
		}

		if unknown := verdict.Lock() == capability.LockUnknown; unknown != (op.Kind() == ir.KindRaw) {
			t.Errorf("%s declares %s", op.Kind(), verdict.Lock())
		}
	}

	t.Log("The inverse of what this test asserted until M9-T3: every operation but one now carries a")
	t.Log("verdict resolved from the ALGORITHM the server applies. raw keeps LockUnknown permanently,")
	t.Log("because nothing can know what an operator's own SQL does -- and the point is that")
	t.Log("\"unknown means unclassified\" is the wrong reading of the verdict.")
}

func TestAColumnWithAUUIDDefaultIsRefusedOnAServerWritingABinaryLog(t *testing.T) {
	op := ir.AddColumn{Table: "users", Column: ir.Column{Name: "token",
		Type: mustType(t, "uuid"), Nullable: true, Default: ir.Call(ir.FuncUUID)}}

	version := serverVersion{variant: MySQL, major: 8, minor: 0, patch: 46}

	logged := declaredSet(t, serverFacts{version: version, logBin: true}).Resolve(op)
	if logged.Allowed() {
		t.Error("a uuid default is declared allowed on a MySQL writing a binary log")
	}

	for _, phrase := range []string{"1674", "log_bin", "replica", "token"} {
		if !strings.Contains(logged.Reason(), phrase) {
			t.Errorf("the refusal does not mention %q: %s", phrase, logged.Reason())
		}
	}

	if !declaredSet(t, serverFacts{version: version}).Resolve(op).Allowed() {
		t.Error("the same column is refused on a server with no binary log, which accepts it")
	}

	if !declaredSet(t, serverFacts{
		version: serverVersion{variant: MariaDB, major: 11, minor: 4, patch: 13},
		logBin:  true,
	}).Resolve(op).Allowed() {
		t.Error("MariaDB is refused, and it accepts the statement with its binary log on")
	}

	t.Log("Measured rather than cited, and narrowly: ALTER TABLE ... ADD COLUMN ... DEFAULT (UUID())")
	t.Log("is error 1674 on MySQL 8.0.46 with log_bin on -- on an empty table too, and under")
	t.Log("binlog_format=ROW -- because the column is materialized into every row and a replica would")
	t.Log("compute different values. SET sql_log_bin=0 makes it pass, which is what says the binary")
	t.Log("log is the condition. MariaDB 11.4.13 started with --log-bin accepts it, so the refusal is")
	t.Log("MySQL's alone, and the server is asked rather than the variant assumed.")
}

func TestTheOtherThreeDefaultFunctionsAreNotCaughtByThatRefusal(t *testing.T) {
	version := serverVersion{variant: MySQL, major: 8, minor: 0, patch: 46}
	set := declaredSet(t, serverFacts{version: version, logBin: true})

	for _, function := range []ir.Function{
		ir.FuncCurrentTimestamp, ir.FuncCurrentDate, ir.FuncCurrentTime,
	} {
		op := ir.AddColumn{Table: "users", Column: ir.Column{Name: "stamped",
			Type: mustType(t, "timestamptz"), Nullable: true, Default: ir.Call(function)}}

		if !set.Resolve(op).Allowed() {
			t.Errorf("the %s default is refused: %s", function, set.Resolve(op).Reason())
		}
	}

	literal := ir.AddColumn{Table: "users", Column: ir.Column{Name: "nickname",
		Type: mustType(t, "string(64)"), Nullable: true, Default: ir.Literal("anonymous")}}

	if !set.Resolve(literal).Allowed() {
		t.Error("a literal default is refused")
	}

	t.Log("CURDATE() is a parenthesised expression default like UUID() is and MySQL accepts it,")
	t.Log("measured -- so the condition is the value differing per row rather than the syntax. A")
	t.Log("refusal keyed to isExpressionDefault would have rejected three working defaults.")
}
