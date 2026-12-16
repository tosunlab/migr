package postgres

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// typeExistsQuery reports whether a type of a name is already there in this session's namespace.
const typeExistsQuery = `SELECT EXISTS (SELECT 1 FROM pg_type t
 JOIN pg_namespace n ON n.oid = t.typnamespace
 WHERE n.nspname = current_schema() AND t.typname = $1)`

// columnTypeQuery reads a column's live type: its name, whether it is an enum, whether migr owns it, and its default.
const columnTypeQuery = `SELECT t.typname, t.typtype = 'e',
       coalesce(obj_description(t.oid, 'pg_type'), '') = $3,
       coalesce(pg_get_expr(d.adbin, d.adrelid), '')
  FROM pg_attribute a
  JOIN pg_class c ON c.oid = a.attrelid
  JOIN pg_namespace n ON n.oid = c.relnamespace
  JOIN pg_type t ON t.oid = a.atttypid
  LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
 WHERE n.nspname = current_schema() AND c.relname = $1 AND a.attname = $2 AND NOT a.attisdropped`

// typeUserRelkinds are the relations whose own column holding a type a label change must rewrite: a table, a
// partitioned or foreign table, or a composite type. An index, a view, and a materialized view are not among them --
// a view or matview cannot have its column's type altered anyway, so counting one would force a rebuild ADD VALUE avoids.
const typeUserRelkinds = `('r', 'p', 'f', 'c')`

// otherUsersQuery counts the columns of a type other than the one named, so a drop knows it frees the type.
const otherUsersQuery = `SELECT count(*)
  FROM pg_attribute a
  JOIN pg_class c ON c.oid = a.attrelid
  JOIN pg_namespace n ON n.oid = c.relnamespace
  JOIN pg_type t ON t.oid = a.atttypid
 WHERE n.nspname = current_schema() AND t.typname = $1 AND NOT a.attisdropped
   AND c.relkind IN ` + typeUserRelkinds + ` AND NOT c.relispartition
   AND NOT (c.relname = $2 AND a.attname = $3)`

// tableUsersQuery counts the columns of a type outside one table, so a drop_table knows it frees the type.
const tableUsersQuery = `SELECT count(*)
  FROM pg_attribute a
  JOIN pg_class c ON c.oid = a.attrelid
  JOIN pg_namespace n ON n.oid = c.relnamespace
  JOIN pg_type t ON t.oid = a.atttypid
 WHERE n.nspname = current_schema() AND t.typname = $1 AND NOT a.attisdropped
   AND c.relkind IN ` + typeUserRelkinds + ` AND NOT c.relispartition AND c.relname <> $2`

// checkDependentsQuery lists the check constraints whose key includes a column, which a USING rebuild cannot carry.
const checkDependentsQuery = `SELECT c.conname
  FROM pg_constraint c
  JOIN pg_class t ON t.oid = c.conrelid
  JOIN pg_namespace n ON n.oid = t.relnamespace
  JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = ANY (c.conkey)
 WHERE n.nspname = current_schema() AND t.relname = $1 AND c.contype = 'c' AND a.attname = $2
 ORDER BY c.conname`

// dependentIndexQuery lists a table's indexes with a predicate or an expression key, with both texts, for the ones that name a column.
const dependentIndexQuery = `SELECT i.relname,
       coalesce(pg_get_expr(x.indpred, x.indrelid), ''),
       coalesce(pg_get_expr(x.indexprs, x.indrelid), '')
  FROM pg_index x
  JOIN pg_class i ON i.oid = x.indexrelid
  JOIN pg_class t ON t.oid = x.indrelid
  JOIN pg_namespace n ON n.oid = t.relnamespace
 WHERE n.nspname = current_schema() AND t.relname = $1
   AND (x.indpred IS NOT NULL OR x.indexprs IS NOT NULL)
 ORDER BY i.relname`

// liveColumn is what the catalog holds about a column an enum operation is about to change or drop.
type liveColumn struct {
	// typeName is the column's own type's name, which an owned enum is dropped by.
	typeName string
	// enum reports whether that type is an enum.
	enum bool
	// owned reports whether migr created the type, so only its own types are altered or dropped.
	owned bool
	// def is the column's default expression as the catalog renders it, empty where it has none.
	def string
}

// Expand returns the statements one deferred operation becomes against this database.
func (c *pgConn) Expand(ctx context.Context, op ir.Operation) ([]driver.Statement, error) {
	switch o := op.(type) {
	case ir.CreateTable:
		return c.expandCreateTable(ctx, o)
	case ir.AddColumn:
		return c.expandAddColumn(ctx, o)
	case ir.DropColumn:
		return c.expandDropColumn(ctx, o)
	case ir.DropTable:
		return c.expandDropTable(ctx, o)
	case ir.AlterColumn:
		return c.expandAlterColumn(ctx, o)
	default:
		return nil, fmt.Errorf("%s has no expansion for %s", Name, op.Kind())
	}
}

// expandCreateTable creates an owned enum type for each enum column, then the table using those types.
func (c *pgConn) expandCreateTable(ctx context.Context, op ir.CreateTable) ([]driver.Statement, error) {
	if problem := checkIdentifier("table", op.Table); problem != "" {
		return nil, refuse(op, problem)
	}

	taken := map[string]bool{}
	names := map[string]string{}

	var stmts []driver.Statement

	for _, column := range op.Columns {
		if !enumColumn(column) {
			continue
		}

		created, name, err := c.createEnumFor(ctx, op.Table, column, taken)
		if err != nil {
			return nil, err
		}

		names[column.Name], stmts = name, append(stmts, created...)
	}

	table, err := renderCreateTable(op, names)
	if err != nil {
		return nil, err
	}

	return append(stmts, table...), nil
}

// expandAddColumn creates the column's owned enum type, then adds the column using it, with its comment.
func (c *pgConn) expandAddColumn(ctx context.Context, op ir.AddColumn) ([]driver.Statement, error) {
	if problem := checkIdentifier("table", op.Table); problem != "" {
		return nil, refuse(op, problem)
	}

	if problem := checkColumn(op.Column); problem != "" {
		return nil, refuse(op, problem)
	}

	created, name, err := c.createEnumFor(ctx, op.Table, op.Column, map[string]bool{})
	if err != nil {
		return nil, err
	}

	stmts := append(created, one("ALTER TABLE "+quote(op.Table)+" ADD COLUMN "+
		enumColumnDefinition(op.Column, name))...)

	if op.Column.Comment != nil {
		stmts = append(stmts, one(commentOn(columnTarget(op.Table, op.Column.Name), op.Column.Comment))...)
	}

	return stmts, nil
}

// expandDropColumn drops the column and, where migr owns the enum type and nothing else uses it, the type.
func (c *pgConn) expandDropColumn(ctx context.Context, op ir.DropColumn) ([]driver.Statement, error) {
	if problem := checkTableColumn(op.Table, op.Column); problem != "" {
		return nil, refuse(op, problem)
	}

	stmts := one("ALTER TABLE " + quote(op.Table) + " DROP COLUMN " + quote(op.Column))

	live, err := c.liveColumnOf(ctx, op.Table, op.Column)
	if err != nil || !live.enum || !live.owned {
		return stmts, err
	}

	others, err := c.otherUsers(ctx, live.typeName, op.Table, op.Column)
	if err != nil {
		return nil, err
	}

	if others == 0 {
		stmts = append(stmts, one("DROP TYPE "+quote(live.typeName))...)
	}

	return stmts, nil
}

// expandDropTable drops the table and every owned enum type no column outside it still uses.
func (c *pgConn) expandDropTable(ctx context.Context, op ir.DropTable) ([]driver.Statement, error) {
	if problem := checkIdentifier("table", op.Table); problem != "" {
		return nil, refuse(op, problem)
	}

	drops, err := c.ownedEnumsFreedBy(ctx, op)
	if err != nil {
		return nil, err
	}

	stmts := one("DROP TABLE " + quote(op.Table))
	for _, name := range drops {
		stmts = append(stmts, one("DROP TYPE "+quote(name))...)
	}

	return stmts, nil
}

// ownedEnumsFreedBy lists the owned enum types that only the dropped table's columns use, each once, in from order.
func (c *pgConn) ownedEnumsFreedBy(ctx context.Context, op ir.DropTable) ([]string, error) {
	var drops []string

	seen := map[string]bool{}

	for _, column := range op.From.Columns {
		if !enumColumn(column) {
			continue
		}

		live, err := c.liveColumnOf(ctx, op.Table, column.Name)
		if err != nil {
			return nil, err
		}

		if !live.enum || !live.owned || seen[live.typeName] {
			continue
		}

		others, err := c.tableUsers(ctx, live.typeName, op.Table)
		if err != nil {
			return nil, err
		}

		if others == 0 {
			seen[live.typeName], drops = true, append(drops, live.typeName)
		}
	}

	return drops, nil
}

// expandAlterColumn changes an enum column: no type change, appending labels in place, or rebuilding the type.
func (c *pgConn) expandAlterColumn(ctx context.Context, op ir.AlterColumn) ([]driver.Statement, error) {
	if problem := checkTableColumn(op.Table, op.Column); problem != "" {
		return nil, refuse(op, problem)
	}

	live, err := c.liveColumnOf(ctx, op.Table, op.Column)
	if err != nil {
		return nil, err
	}

	old, oldEnum := enumLabels(alterFrom(op))
	next, toEnum := op.Type.Values()

	if oldEnum && toEnum && slices.Equal(old, next) {
		changes := applyColumnChanges(op)
		if len(changes) == 0 {
			return nil, refuse(op, "this alter_column changes nothing: the column already has this "+
				"enum's labels, and its nullability and default are unchanged")
		}

		return changes, nil
	}

	appended, took, err := c.appendLabels(ctx, op, live, old, next, oldEnum, toEnum)
	if took || err != nil {
		return appended, err
	}

	return c.rebuildColumnType(ctx, op, live)
}

// appendLabels returns the ADD VALUE statements, with the alteration's other changes, where this is an insertion-only change migr may make in place.
func (c *pgConn) appendLabels(ctx context.Context, op ir.AlterColumn, live liveColumn,
	old, next []string, oldEnum, toEnum bool,
) ([]driver.Statement, bool, error) {
	if !oldEnum || !toEnum || !live.enum || !live.owned || !onlyInsertions(old, next) {
		return nil, false, nil
	}

	sole, err := c.otherUsers(ctx, live.typeName, op.Table, op.Column)
	if err != nil || sole != 0 {
		return nil, false, err
	}

	if op.Default != nil && defaultNamesInserted(op.Default, old, next) {
		return nil, false, nil
	}

	stmts := addValueStatements(live.typeName, old, next)

	return append(stmts, applyColumnChanges(op)...), true, nil
}

// applyColumnChanges renders the nullability and default statements an alteration carries beside its type.
func applyColumnChanges(op ir.AlterColumn) []driver.Statement {
	var stmts []driver.Statement

	if op.Nullable != nil {
		stmts = append(stmts, one("ALTER TABLE "+quote(op.Table)+" ALTER COLUMN "+quote(op.Column)+
			" "+nullabilityChange(*op.Nullable))...)
	}

	if op.DropDefault {
		stmts = append(stmts, setDefault(op.Table, op.Column, "DROP DEFAULT"))
	} else if op.Default != nil {
		stmts = append(stmts, setDefault(op.Table, op.Column, "SET "+defaultClause(op.Default)))
	}

	return stmts
}

// defaultNamesInserted reports a literal default that names a label this change is adding, which cannot be set in the same transaction.
func defaultNamesInserted(d *ir.Default, old, next []string) bool {
	if d.Literal == nil {
		return false
	}

	return slices.Contains(next, *d.Literal) && !slices.Contains(old, *d.Literal)
}

// addValueStatements renders one ALTER TYPE ADD VALUE per inserted label, in the part's transaction since the engine cannot split an expanded no-transaction statement out.
func addValueStatements(typeName string, old, next []string) []driver.Statement {
	present := make(map[string]bool, len(old))
	for _, label := range old {
		present[label] = true
	}

	var stmts []driver.Statement

	for at, label := range next {
		if present[label] {
			continue
		}

		stmts = append(stmts, driver.Statement{
			SQL: "ALTER TYPE " + quote(typeName) + " ADD VALUE " + quoteLiteral(label) +
				addValuePosition(next, at, present) + terminator})
	}

	return stmts
}

// addValuePosition places a new label before the first following label the type already has, or at the end.
func addValuePosition(next []string, at int, present map[string]bool) string {
	for _, label := range next[at+1:] {
		if present[label] {
			return " BEFORE " + quoteLiteral(label)
		}
	}

	return ""
}

// rebuildColumnType changes a column's type through text, creating and dropping owned enum types as it needs.
func (c *pgConn) rebuildColumnType(ctx context.Context, op ir.AlterColumn, live liveColumn,
) ([]driver.Statement, error) {
	if problem, err := c.rebuildBlockers(ctx, op); err != nil {
		return nil, err
	} else if problem != "" {
		return nil, refuse(op, problem)
	}

	target, created, err := c.targetType(ctx, op)
	if err != nil {
		return nil, err
	}

	stmts := append(created, setDefault(op.Table, op.Column, "DROP DEFAULT"))
	stmts = append(stmts, one("ALTER TABLE "+quote(op.Table)+" ALTER COLUMN "+quote(op.Column)+
		" TYPE "+target+" USING "+quote(op.Column)+"::text::"+target)...)

	if restore, ok := restoreDefault(op, live); ok {
		stmts = append(stmts, setDefault(op.Table, op.Column, restore))
	}

	if op.Nullable != nil {
		stmts = append(stmts, one("ALTER TABLE "+quote(op.Table)+" ALTER COLUMN "+quote(op.Column)+
			" "+nullabilityChange(*op.Nullable))...)
	}

	dropped, err := c.dropOldEnum(ctx, op, live)
	if err != nil {
		return nil, err
	}

	return append(stmts, dropped...), nil
}

// targetType names and spells the type a rebuild moves to: a fresh owned enum, or a plain type this driver spells.
func (c *pgConn) targetType(ctx context.Context, op ir.AlterColumn) (string, []driver.Statement, error) {
	values, toEnum := op.Type.Values()
	if !toEnum {
		if problem := checkType(fmt.Sprintf("column %q", op.Column), *op.Type); problem != "" {
			return "", nil, refuse(op, problem)
		}

		return nativeType(*op.Type), nil, nil
	}

	name, err := c.freeTypeName(ctx, op.Table, op.Column, map[string]bool{})
	if err != nil {
		return "", nil, err
	}

	return quote(name), createOwnedEnum(name, values), nil
}

// rebuildBlockers reports a check or partial index that names a label, which a USING rebuild cannot carry across the type change.
func (c *pgConn) rebuildBlockers(ctx context.Context, op ir.AlterColumn) (string, error) {
	names, err := c.dependentExpressions(ctx, op.Table, op.Column)
	if err != nil || len(names) == 0 {
		return "", err
	}

	return "the type change would rebuild column " + quote(op.Column) + ", but " +
		strings.Join(names, ", ") + " name it in an expression a USING cast cannot carry across the " +
		"type change -- drop them before this migration and recreate them after", nil
}

// dependentExpressions names the check constraints and partial indexes whose expression a rebuild of a column would break.
func (c *pgConn) dependentExpressions(ctx context.Context, table, column string) ([]string, error) {
	var names []string

	checks, err := c.runner().Query(ctx, checkDependentsQuery, table, column)
	if err != nil {
		return nil, fmt.Errorf("%s reading the checks on %s.%s: %w", Name, quote(table), quote(column), err)
	}

	for checks.Next() {
		var name string
		if err := checks.Scan(&name); err != nil {
			checks.Close()

			return nil, fmt.Errorf("%s reading the checks on %s.%s: %w", Name, quote(table), quote(column), err)
		}

		names = append(names, "check "+quote(name))
	}

	checks.Close()

	if err := checks.Err(); err != nil {
		return nil, fmt.Errorf("%s reading the checks on %s.%s: %w", Name, quote(table), quote(column), err)
	}

	return c.indexDependents(ctx, table, column, names)
}

// indexDependents adds the partial and expression indexes whose predicate or key names a column to the dependents found.
func (c *pgConn) indexDependents(ctx context.Context, table, column string, names []string,
) ([]string, error) {
	rows, err := c.runner().Query(ctx, dependentIndexQuery, table)
	if err != nil {
		return nil, fmt.Errorf("%s reading the indexes on %s: %w", Name, quote(table), err)
	}

	defer rows.Close()

	for rows.Next() {
		var name, predicate, expressions string
		if err := rows.Scan(&name, &predicate, &expressions); err != nil {
			return nil, fmt.Errorf("%s reading the indexes on %s: %w", Name, quote(table), err)
		}

		if schema.Spells(predicate, column) || schema.Spells(expressions, column) {
			names = append(names, "index "+quote(name))
		}
	}

	return names, rows.Err()
}

// dropOldEnum drops the column's prior enum type where migr owned it and nothing else uses it now.
func (c *pgConn) dropOldEnum(ctx context.Context, op ir.AlterColumn, live liveColumn,
) ([]driver.Statement, error) {
	if !live.enum || !live.owned {
		return nil, nil
	}

	others, err := c.otherUsers(ctx, live.typeName, op.Table, op.Column)
	if err != nil || others != 0 {
		return nil, err
	}

	return one("DROP TYPE " + quote(live.typeName)), nil
}

// setDefault renders one ALTER COLUMN that sets or drops a column's default.
func setDefault(table, column, clause string) driver.Statement {
	return driver.Statement{SQL: "ALTER TABLE " + quote(table) + " ALTER COLUMN " + quote(column) +
		" " + clause + terminator}
}

// restoreDefault renders the SET DEFAULT a rebuilt column keeps, as a bare literal the new type recasts.
func restoreDefault(op ir.AlterColumn, live liveColumn) (string, bool) {
	if op.DropDefault {
		return "", false
	}

	if op.Default != nil {
		return "SET " + defaultClause(op.Default), true
	}

	if live.def == "" {
		return "", false
	}

	if value, literal := quotedLiteral(live.def); literal {
		return "SET DEFAULT " + quoteLiteral(value), true
	}

	if bareLiteral(live.def) {
		return "SET DEFAULT " + quoteLiteral(live.def), true
	}

	return "SET DEFAULT " + live.def, true
}

// onlyInsertions reports whether the new labels are the old ones in order with at least one label inserted and none removed or moved.
func onlyInsertions(old, next []string) bool {
	if len(next) <= len(old) {
		return false
	}

	at := 0
	for _, label := range next {
		if at < len(old) && old[at] == label {
			at++
		}
	}

	return at == len(old)
}

// createEnumFor picks a free owned-type name for an enum column and returns the statements creating it.
func (c *pgConn) createEnumFor(ctx context.Context, table string, column ir.Column,
	taken map[string]bool,
) ([]driver.Statement, string, error) {
	values, _ := column.Type.Values()

	name, err := c.freeTypeName(ctx, table, column.Name, taken)
	if err != nil {
		return nil, "", err
	}

	taken[name] = true

	return createOwnedEnum(name, values), name, nil
}

// createOwnedEnum renders a type and the comment that marks it migr's own.
func createOwnedEnum(name string, values []string) []driver.Statement {
	return []driver.Statement{
		{SQL: "CREATE TYPE " + quote(name) + " AS ENUM (" + enumValues(values) + ")" + terminator},
		{SQL: "COMMENT ON TYPE " + quote(name) + " IS " + quoteLiteral(ownedEnumComment) + terminator},
	}
}

// enumValues renders an enum's labels as a comma-separated list of string literals, in order.
func enumValues(values []string) string {
	quoted := make([]string, len(values))
	for i, value := range values {
		quoted[i] = quoteLiteral(value)
	}

	return strings.Join(quoted, ", ")
}

// enumColumnDefinition renders an enum column with the name of the owned type it uses.
func enumColumnDefinition(c ir.Column, typeName string) string {
	definition := quote(c.Name) + " " + quote(typeName)

	if !c.Nullable {
		definition += " NOT NULL"
	}

	if clause := defaultClause(c.Default); clause != "" {
		definition += " " + clause
	}

	return definition
}

// renderCreateTable renders a CREATE TABLE where each enum column takes the owned type named for it.
func renderCreateTable(op ir.CreateTable, enumNames map[string]string) ([]driver.Statement, error) {
	if problem := checkIdentifier("table", op.Table); problem != "" {
		return nil, refuse(op, problem)
	}

	lines := make([]string, 0, len(op.Columns)+1)
	for _, column := range op.Columns {
		if name, isEnum := enumNames[column.Name]; isEnum {
			lines = append(lines, indent+enumColumnDefinition(column, name))

			continue
		}

		if problem := checkColumn(column); problem != "" {
			return nil, refuse(op, problem)
		}

		lines = append(lines, indent+columnDefinition(column))
	}

	if len(op.PrimaryKey) > 0 {
		lines = append(lines, indent+"PRIMARY KEY ("+quoteAll(op.PrimaryKey)+")")
	}

	table := one("CREATE TABLE " + quote(op.Table) + " (\n" + strings.Join(lines, ",\n") + "\n)")

	return append(table, inlineComments(op.Table, op.Comment, op.Columns)...), nil
}

// freeTypeName names an enum type <table>_<column>, within the identifier limit, at the first free suffix.
func (c *pgConn) freeTypeName(ctx context.Context, table, column string, taken map[string]bool,
) (string, error) {
	base := baseTypeName(table, column)

	for suffix := range 100000 {
		candidate := base
		if suffix > 0 {
			candidate = fmt.Sprintf("%s%d", base, suffix)
		}

		if taken[candidate] {
			continue
		}

		exists, err := c.typeExists(ctx, candidate)
		if err != nil {
			return "", err
		}

		if !exists {
			return candidate, nil
		}
	}

	return "", fmt.Errorf("%s could not find a free enum type name based on %q", Name, base)
}

// suffixRoom is how many bytes freeTypeName keeps for the numeric suffix it may add to a base name.
const suffixRoom = 6

// enumSuffix ends every owned enum type name, so it never collides with the row type a later table of that name has.
const enumSuffix = "_enum"

// baseTypeName names an owned enum type <table>_<column>_enum, within the identifier limit, leaving room for a suffix.
func baseTypeName(table, column string) string {
	stem := table + "_" + column

	room := maxIdentifier - suffixRoom - len(enumSuffix)
	if len(stem) > room {
		stem = truncateBytes(stem, room)
	}

	return stem + enumSuffix
}

// truncateBytes shortens a string to a byte budget, backing off to a rune boundary so no character is split.
func truncateBytes(s string, budget int) string {
	if len(s) <= budget {
		return s
	}

	for budget > 0 && !utf8.RuneStart(s[budget]) {
		budget--
	}

	return s[:budget]
}

// typeExists reports whether a type of a name is already there in this session's namespace.
func (c *pgConn) typeExists(ctx context.Context, name string) (bool, error) {
	var exists bool
	if err := c.runner().QueryRow(ctx, typeExistsQuery, name).Scan(&exists); err != nil {
		return false, fmt.Errorf("%s reading whether the type %s exists: %w", Name, quote(name), err)
	}

	return exists, nil
}

// liveColumnOf reads what the catalog holds about a column an enum operation changes or drops.
func (c *pgConn) liveColumnOf(ctx context.Context, table, column string) (liveColumn, error) {
	var live liveColumn

	err := c.runner().QueryRow(ctx, columnTypeQuery, table, column, ownedEnumComment).
		Scan(&live.typeName, &live.enum, &live.owned, &live.def)
	if errors.Is(err, pgx.ErrNoRows) {
		return liveColumn{}, nil
	}

	if err != nil {
		return liveColumn{}, fmt.Errorf("%s reading the live type of %s.%s: %w", Name,
			quote(table), quote(column), err)
	}

	return live, nil
}

// otherUsers counts the columns of a type other than the one named, so a drop knows the type is free.
func (c *pgConn) otherUsers(ctx context.Context, typeName, table, column string) (int, error) {
	var count int
	if err := c.runner().QueryRow(ctx, otherUsersQuery, typeName, table, column).Scan(&count); err != nil {
		return 0, fmt.Errorf("%s counting the users of the type %s: %w", Name, quote(typeName), err)
	}

	return count, nil
}

// tableUsers counts the columns of a type outside one table, so a drop_table knows the type is free.
func (c *pgConn) tableUsers(ctx context.Context, typeName, table string) (int, error) {
	var count int
	if err := c.runner().QueryRow(ctx, tableUsersQuery, typeName, table).Scan(&count); err != nil {
		return 0, fmt.Errorf("%s counting the users of the type %s: %w", Name, quote(typeName), err)
	}

	return count, nil
}

// enumLabels returns an enum type's labels in order, and false for a type that is not an enum.
func enumLabels(t *schema.Type) ([]string, bool) {
	if t == nil {
		return nil, false
	}

	return t.Values()
}
