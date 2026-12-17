package postgres

import (
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/ir"
)

func TestCompileCreateSequenceSpellsEveryAttribute(t *testing.T) {
	statements := sql(t, ir.CreateSequence{Sequence: "s"})

	want := `CREATE SEQUENCE "s" AS bigint INCREMENT BY 1 MINVALUE 1 NO MAXVALUE START WITH 1 CACHE 1 NO CYCLE;`
	if len(statements) != 1 || statements[0] != want {
		t.Errorf("a bare sequence compiled to %v, want every attribute spelled", statements)
	}
}

func TestADescendingSequenceOpensTheMinAndSpellsTheMax(t *testing.T) {
	statements := sql(t, ir.CreateSequence{Sequence: "s",
		SequenceDef: ir.SequenceDef{Increment: new(int64(-1))}})

	want := `CREATE SEQUENCE "s" AS bigint INCREMENT BY -1 NO MINVALUE MAXVALUE -1 START WITH -1 CACHE 1 NO CYCLE;`
	if len(statements) != 1 || statements[0] != want {
		t.Errorf("a descending sequence compiled to %v", statements)
	}
}

func TestCompileAlterSequenceRestatesTheDefinitionWithoutRestarting(t *testing.T) {
	statements := sql(t, ir.AlterSequence{Sequence: "s",
		Set: ir.SequenceDef{Increment: new(int64(10)), Min: new(int64(100))}, From: &ir.SequenceDef{}})

	if len(statements) != 1 {
		t.Fatalf("alter_sequence compiled to %d statements: %v", len(statements), statements)
	}

	if strings.Contains(statements[0], "RESTART") {
		t.Error("alter_sequence must not RESTART: the value the sequence has reached stays where it is")
	}

	want := `ALTER SEQUENCE "s" AS bigint INCREMENT BY 10 MINVALUE 100 NO MAXVALUE START WITH 100 CACHE 1 NO CYCLE;`
	if statements[0] != want {
		t.Errorf("alter_sequence compiled to %q", statements[0])
	}
}

func TestCompileDropSequenceNeverCascades(t *testing.T) {
	statements := sql(t, ir.DropSequence{Sequence: "s"})

	if len(statements) != 1 || statements[0] != `DROP SEQUENCE "s";` {
		t.Errorf("drop_sequence compiled to %v, and must not cascade to a default that draws on it", statements)
	}
}

func TestAnOverlongSequenceNameIsRefused(t *testing.T) {
	refusalFor(t, ir.CreateSequence{Sequence: strings.Repeat("a", maxIdentifier+1)})
}
