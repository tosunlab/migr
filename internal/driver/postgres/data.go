package postgres

import (
	"fmt"
	"strings"

	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// The data operations compile against PostgreSQL's assignment rule, which is the strict one: a text
// expression is not assigned to an integer, boolean, numeric, date or json column at all, so a
// transform is cast to the target's native type explicitly. A backfill literal needs no cast,
// since a quoted literal is untyped until the column types it -- both measured on 16 and 17.

// compileDataCopy renders an insert of every row of one table into another, column by column.
func compileDataCopy(op ir.DataCopy) ([]driver.Statement, error) {
	if problem := checkDataCopy(op); problem != "" {
		return nil, refuse(op, problem)
	}

	return append(one(copyHead(op)), advanceWrittenIdentities(op)...), nil
}

// copyHead renders the insert a copy is, up to the clause a chunk narrows it by.
func copyHead(op ir.DataCopy) string {
	read := make([]string, len(op.Columns))
	written := make([]string, len(op.Columns))

	for i, pair := range op.Columns {
		read[i], written[i] = quote(pair.From), quote(pair.To)
	}

	return "INSERT INTO " + quote(op.To) + " (" + strings.Join(written, ", ") + ")\nSELECT " +
		strings.Join(read, ", ") + " FROM " + quote(op.From)
}

// checkDataCopy reports why PostgreSQL cannot carry either table or any column pair.
func checkDataCopy(op ir.DataCopy) string {
	if problem := checkIdentifier("from", op.From); problem != "" {
		return problem
	}

	if problem := checkIdentifier("to", op.To); problem != "" {
		return problem
	}

	for i, pair := range op.Columns {
		field := fmt.Sprintf("columns[%d]", i)
		if problem := checkColumnNames(field, []string{pair.From, pair.To}); problem != "" {
			return problem
		}
	}

	return ""
}

// compileDataBackfill renders an update writing one value into every NULL of one column.
func compileDataBackfill(op ir.DataBackfill) ([]driver.Statement, error) {
	if problem := checkDataBackfill(op); problem != "" {
		return nil, refuse(op, problem)
	}

	return one(backfillHead(op) + " WHERE " + backfillCondition(op)), nil
}

// checkDataBackfill reports why PostgreSQL cannot carry a backfill's target or the value it writes.
func checkDataBackfill(op ir.DataBackfill) string {
	if problem := checkDataTarget(op.Table, op.Column, op.Type); problem != "" {
		return problem
	}

	return checkDefault(fmt.Sprintf("column %q", op.Column), op.Value)
}

// backfillHead renders the update a backfill is, up to its WHERE.
func backfillHead(op ir.DataBackfill) string {
	return "UPDATE " + quote(op.Table) + " SET " + quote(op.Column) + " = " + backfilled(op.Value)
}

// backfillCondition renders what keeps a backfill to the NULLs of its column.
func backfillCondition(op ir.DataBackfill) string {
	return quote(op.Column) + " IS NULL"
}

// backfilled renders a backfill's value as the default clause would, without the DEFAULT keyword.
func backfilled(d *ir.Default) string {
	if d.Literal != nil {
		return quoteLiteral(*d.Literal)
	}

	return nativeFunction(d.Function)
}

// compileDataTransform renders an update rewriting one column of every row from another.
func compileDataTransform(op ir.DataTransform) ([]driver.Statement, error) {
	if problem := checkDataTransform(op); problem != "" {
		return nil, refuse(op, problem)
	}

	return append(one(transformHead(op)), advanceWrittenIdentities(op)...), nil
}

// writtenColumns names the table a data operation writes to and the columns it writes, for the ones that set values.
func writtenColumns(op ir.Operation) (string, []string) {
	switch o := op.(type) {
	case ir.DataCopy:
		columns := make([]string, len(o.Columns))
		for i, pair := range o.Columns {
			columns[i] = pair.To
		}

		return o.To, columns
	case ir.DataTransform:
		return o.Table, []string{o.Column}
	default:
		return "", nil
	}
}

// advanceWrittenIdentities is the statements that leave each written column's identity sequence past the values written, none where it wrote nowhere.
func advanceWrittenIdentities(op ir.Operation) []driver.Statement {
	table, columns := writtenColumns(op)
	if len(columns) == 0 {
		return nil
	}

	return one(advanceIdentity(table, columns))
}

// advanceIdentity renders the block advancing each written column's identity sequence to its written maximum only where that leads the counter, reading the maximum after the column is known to own a sequence.
func advanceIdentity(table string, columns []string) string {
	literals := make([]string, len(columns))
	for i, column := range columns {
		literals[i] = quoteLiteral(column)
	}

	body := "DECLARE seq text; mx bigint; cur bigint; tbl text := " + quoteLiteral(table) + "; col text;\n" +
		"BEGIN\n" +
		"  FOREACH col IN ARRAY ARRAY[" + strings.Join(literals, ", ") + "] LOOP\n" +
		"    seq := pg_get_serial_sequence(quote_ident(tbl), col);\n" +
		"    IF seq IS NULL THEN CONTINUE; END IF;\n" +
		"    EXECUTE format('SELECT max(%I) FROM %I', col, tbl) INTO mx;\n" +
		"    IF mx IS NULL THEN CONTINUE; END IF;\n" +
		"    SELECT COALESCE(pg_sequence_last_value(seq::regclass), s.seqmin - 1) INTO cur\n" +
		"      FROM pg_sequence s WHERE s.seqrelid = seq::regclass;\n" +
		"    IF mx > cur THEN PERFORM setval(seq::regclass, mx); END IF;\n" +
		"  END LOOP;\n" +
		"END"

	return "DO " + quoteLiteral(body)
}

// checkDataTransform reports why PostgreSQL cannot carry a transform's target or the column it reads.
func checkDataTransform(op ir.DataTransform) string {
	if problem := checkDataTarget(op.Table, op.Column, op.Type); problem != "" {
		return problem
	}

	return checkIdentifier("from", op.From)
}

// transformHead renders the update a transform is, up to the clause a chunk narrows it by.
func transformHead(op ir.DataTransform) string {
	return "UPDATE " + quote(op.Table) + " SET " + quote(op.Column) + " = CAST(" +
		transformed(op.Function, quote(op.From)) + " AS " + nativeType(op.Type) + ")"
}

// transformed applies a transform function to a source, the text functions over its text.
func transformed(f ir.TransformFunction, source string) string {
	switch f {
	case ir.TransformLower:
		return "lower(CAST(" + source + " AS text))"
	case ir.TransformUpper:
		return "upper(CAST(" + source + " AS text))"
	case ir.TransformTrim:
		return "btrim(CAST(" + source + " AS text))"
	case ir.TransformCopy:
		return source
	default:
		return source
	}
}

// checkDataTarget reports why PostgreSQL cannot carry the table, column, or type a data write names.
func checkDataTarget(table, column string, t schema.Type) string {
	if problem := checkTableColumn(table, column); problem != "" {
		return problem
	}

	return checkType(fmt.Sprintf("column %q", column), t)
}
