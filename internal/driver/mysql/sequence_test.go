package mysql

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/capability"
	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/ir"
)

// mariaVerdict is the verdict MariaDB 11.4 declares for one sequence definition, with no server present.
func mariaVerdict(t *testing.T, def ir.SequenceDef) capability.Verdict {
	t.Helper()

	return declaredFor(t, serverVersion{variant: MariaDB, major: 11, minor: 4, patch: 13}).
		Resolve(ir.CreateSequence{Sequence: "s", SequenceDef: def})
}

func TestMariaDBRefusesSequenceDefinitionsItCannotHoldOrReadBack(t *testing.T) {
	for name, tc := range map[string]struct {
		def  ir.SequenceDef
		want string
	}{
		"ascending max at the engine's own highest never reads back": {
			def:  ir.SequenceDef{Max: new(int64(mariaHighest))},
			want: "never reads back",
		},
		"descending min at the engine's own lowest never reads back": {
			def:  ir.SequenceDef{Increment: new(int64(-1)), Min: new(int64(mariaLowest))},
			want: "never reads back",
		},
		"a minimum at int64's floor cannot be parsed": {
			def:  ir.SequenceDef{Min: new(int64(math.MinInt64))},
			want: "cannot parse",
		},
		"an increment at int64's floor cannot be parsed": {
			def:  ir.SequenceDef{Increment: new(int64(math.MinInt64))},
			want: "cannot parse",
		},
		"a descending maximum at int64's ceiling is out of range": {
			def:  ir.SequenceDef{Increment: new(int64(-1)), Min: new(int64(-100)), Max: new(int64(math.MaxInt64))},
			want: "out of range",
		},
		"a cache and increment whose reserved batch overflows int64": {
			def:  ir.SequenceDef{Increment: new(int64(3074457345618258603)), Cache: new(int64(1))},
			want: "overflows",
		},
	} {
		t.Run(name, func(t *testing.T) {
			verdict := mariaVerdict(t, tc.def)
			if verdict.Allowed() {
				t.Fatalf("MariaDB accepted a definition the server rejects: %+v", tc.def)
			}

			if !strings.Contains(verdict.Reason(), tc.want) {
				t.Errorf("refusal %q does not mention %q", verdict.Reason(), tc.want)
			}
		})
	}

	t.Log("Measured on 11.4: int64's floor is a 1064 parse error; int64's ceiling as a maximum and a")
	t.Log("cache*increment that overflows are 4085; a bound at MariaDB's own extreme reads back absent,")
	t.Log("so the server would fail midway where DDL does not roll back -- each is refused up front.")
}

func TestMariaDBHoldsSequenceDefinitionsAtTheEngineBoundary(t *testing.T) {
	for name, def := range map[string]ir.SequenceDef{
		"ascending max at int64's ceiling folds to absent and is spelled as the engine's highest": {
			Max: new(int64(math.MaxInt64)),
		},
		"an increment one below the cache-1 ceiling is held": {
			Increment: new(int64(3074457345618258602)), Cache: new(int64(1)),
		},
		"a bound one inside the engine's own extreme is held": {
			Max: new(int64(mariaHighest - 1)),
		},
	} {
		t.Run(name, func(t *testing.T) {
			if verdict := mariaVerdict(t, def); !verdict.Allowed() {
				t.Errorf("MariaDB refused a definition the server holds (%+v): %q", def, verdict.Reason())
			}
		})
	}
}

func TestAZeroIncrementSequenceIsMarkedBeyondAndStillValidates(t *testing.T) {
	def := sequenceDefOf(1, mariaHighest, 1, 0, 1000, 0)

	if err := def.Validate(); err != nil {
		t.Fatalf("a zero-increment sequence read from MariaDB does not validate: %v", err)
	}

	if sequenceBeyond(0, 1000) == nil {
		t.Error("a zero-increment sequence is not marked unrepresentable, so a whole-database")
		t.Error("introspection that reads one fails Snapshot.Validate instead of describing it")
	}
}

// mariaConn is a session reporting itself as MariaDB, enough for the renderers that read no catalog.
func mariaConn() *mysqlConn {
	return &mysqlConn{version: serverVersion{variant: MariaDB, major: 11, minor: 4, patch: 13}}
}

func TestASequenceIsSpelledInMariaDBSyntaxWithEveryAttribute(t *testing.T) {
	c := mariaConn()

	for name, tc := range map[string]struct {
		op   ir.Operation
		want string
	}{
		"create bare takes the neutral defaults, not MariaDB's": {
			op: ir.CreateSequence{Sequence: "s"},
			want: "CREATE SEQUENCE `s` START WITH 1 INCREMENT BY 1 MINVALUE 1 " +
				"MAXVALUE 9223372036854775806 CACHE 1 NOCYCLE;",
		},
		"create descending spells the engine's lowest": {
			op: ir.CreateSequence{Sequence: "s", SequenceDef: ir.SequenceDef{Increment: new(int64(-1))}},
			want: "CREATE SEQUENCE `s` START WITH -1 INCREMENT BY -1 MINVALUE -9223372036854775807 " +
				"MAXVALUE -1 CACHE 1 NOCYCLE;",
		},
		"create fully stated and cycling": {
			op: ir.CreateSequence{Sequence: "s", SequenceDef: ir.SequenceDef{Start: new(int64(1000)),
				Increment: new(int64(5)), Min: new(int64(10)), Max: new(int64(5000)),
				Cache: new(int64(50)), Cycle: true}},
			want: "CREATE SEQUENCE `s` START WITH 1000 INCREMENT BY 5 MINVALUE 10 MAXVALUE 5000 " +
				"CACHE 50 CYCLE;",
		},
		"alter restates the whole definition and never restarts": {
			op: ir.AlterSequence{Sequence: "s", Set: ir.SequenceDef{Increment: new(int64(10)),
				Min: new(int64(100))}, From: &ir.SequenceDef{}},
			want: "ALTER SEQUENCE `s` START WITH 100 INCREMENT BY 10 MINVALUE 100 " +
				"MAXVALUE 9223372036854775806 CACHE 1 NOCYCLE;",
		},
	} {
		t.Run(name, func(t *testing.T) {
			stmts, err := c.Expand(context.Background(), tc.op)
			if err != nil {
				t.Fatalf("expanding %s: %v", tc.op.Kind(), err)
			}

			if len(stmts) != 1 || stmts[0].SQL != tc.want {
				t.Errorf("expanded\n%q\nwant\n%q", stmts, tc.want)
			}
		})
	}

	t.Log("Every attribute is spelled, which is load-bearing: a bare CREATE SEQUENCE on MariaDB")
	t.Log("caches 1000 and leaves MAXVALUE at the engine's own, so a definition left to the engine")
	t.Log("would read back as something no other engine's bare sequence equals.")
}

func TestCreateAndAlterDeferToTheSessionWhileDropCompilesDirectly(t *testing.T) {
	for _, op := range []ir.Operation{
		ir.CreateSequence{Sequence: "s"},
		ir.AlterSequence{Sequence: "s", Set: ir.SequenceDef{Cycle: true}},
	} {
		if _, err := compile(op); !errors.Is(err, driver.ErrNeedsSession) {
			t.Errorf("compiling %s returned %v, want ErrNeedsSession", op.Kind(), err)
		}
	}

	stmts, err := compile(ir.DropSequence{Sequence: "s"})
	if err != nil {
		t.Fatalf("compiling drop_sequence: %v", err)
	}

	if len(stmts) != 1 || stmts[0].SQL != "DROP SEQUENCE `s`;" {
		t.Errorf("drop_sequence compiled to %q, want a direct DROP SEQUENCE", stmts)
	}
}

func TestSequencesAreDeclaredOnMariaDBAndUnsupportedOnMySQL(t *testing.T) {
	for op, emulated := range map[ir.Operation]bool{
		ir.CreateSequence{Sequence: "s"}:                                  true,
		ir.AlterSequence{Sequence: "s", Set: ir.SequenceDef{Cycle: true}}: true,
		ir.DropSequence{Sequence: "s"}:                                    false,
	} {
		maria := declaredFor(t, serverVersion{variant: MariaDB, major: 11, minor: 4, patch: 13}).
			Resolve(op)
		if !maria.Allowed() {
			t.Errorf("MariaDB refuses %s, which it has stand-alone sequences for", op.Kind())
		}

		if (maria.Support() == capability.SupportEmulated) != emulated {
			t.Errorf("MariaDB declares %s as %v, want emulated=%v", op.Kind(), maria, emulated)
		}

		mysql := declaredFor(t, serverVersion{variant: MySQL, major: 8, minor: 0, patch: 46}).Resolve(op)
		if mysql.Allowed() {
			t.Errorf("MySQL accepts %s, which it has no stand-alone sequence for", op.Kind())
		}

		if !strings.Contains(mysql.Reason(), "AUTO_INCREMENT") {
			t.Errorf("the MySQL refusal of %s does not name the alternative: %q", op.Kind(),
				mysql.Reason())
		}
	}
}
