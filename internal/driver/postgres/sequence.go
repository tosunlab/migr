package postgres

import (
	"strconv"
	"strings"

	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/ir"
)

// compileCreateSequence renders a stand-alone sequence with every attribute spelled, none left to the engine.
func compileCreateSequence(op ir.CreateSequence) ([]driver.Statement, error) {
	if problem := checkIdentifier("sequence", op.Sequence); problem != "" {
		return nil, refuse(op, problem)
	}

	return one("CREATE SEQUENCE " + quote(op.Sequence) + " " + sequenceClauses(op.SequenceDef)), nil
}

// compileDropSequence renders a sequence drop, which fails rather than cascading to a default that draws on it.
func compileDropSequence(op ir.DropSequence) ([]driver.Statement, error) {
	if problem := checkIdentifier("sequence", op.Sequence); problem != "" {
		return nil, refuse(op, problem)
	}

	return one("DROP SEQUENCE " + quote(op.Sequence)), nil
}

// compileAlterSequence restates the whole definition in one statement, leaving the value the sequence has reached alone.
func compileAlterSequence(op ir.AlterSequence) ([]driver.Statement, error) {
	if problem := checkIdentifier("sequence", op.Sequence); problem != "" {
		return nil, refuse(op, problem)
	}

	return one("ALTER SEQUENCE " + quote(op.Sequence) + " " + sequenceClauses(op.Set)), nil
}

// sequenceClauses renders how a sequence counts, every attribute explicit from its effective value.
func sequenceClauses(def ir.SequenceDef) string {
	parts := []string{
		"AS bigint",
		"INCREMENT BY " + strconv.FormatInt(def.EffectiveIncrement(), 10),
		boundClause("MINVALUE", def.EffectiveMin()),
		boundClause("MAXVALUE", def.EffectiveMax()),
		"START WITH " + strconv.FormatInt(def.EffectiveStart(), 10),
		"CACHE " + strconv.FormatInt(def.EffectiveCache(), 10),
		cycleClause(def.Cycle),
	}

	return strings.Join(parts, " ")
}

// boundClause renders a sequence bound, or the no-bound form PostgreSQL reads back reliably when it is open.
func boundClause(keyword string, value *int64) string {
	if value == nil {
		return "NO " + keyword
	}

	return keyword + " " + strconv.FormatInt(*value, 10)
}

// cycleClause renders whether a sequence wraps past its last value or stops at it.
func cycleClause(cycle bool) string {
	if cycle {
		return "CYCLE"
	}

	return "NO CYCLE"
}
