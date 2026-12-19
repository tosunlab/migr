package sqlite

import (
	"fmt"
	"slices"
	"strings"

	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// rebuildStrategy is the strategy the seven emulated operations name, in a refusal and in migr plan.
const rebuildStrategy = "table rebuild"

// RebuildStrategy is what migr plan prints beside an emulated operation, exported so a test can ask.
const RebuildStrategy = rebuildStrategy

// rebuildReason names the strategy and what it has to read, and ends every emulated answer.
const rebuildReason = "This is performed by a " + rebuildStrategy + ": copy the rows into a " +
	"table carrying the new definition, drop the original, put the new one in its place, copy " +
	"back, and restore every index and trigger. Building those statements means reading the " +
	"table's current definition out of sqlite_schema, which is why it is compiled against the " +
	"database rather than by Compile alone"

// noSequences is why SQLite refuses a stand-alone sequence: it has no such object at all.
const noSequences = "SQLite has no stand-alone sequence: the only counter it keeps is the one " +
	"AUTOINCREMENT gives a single table's rowid, in sqlite_sequence, which no name addresses and " +
	"no statement can draw a value from"

// noExtensions is why SQLite refuses an extension: what it loads is a library per connection, not a schema object.
const noExtensions = "SQLite has no installed extension: a loadable extension is a shared library " +
	"each connection loads for itself, which the database file does not record and no schema could " +
	"read back. Load it where the application opens its connections"

// noComments is why SQLite refuses a comment: it has nowhere to keep one that a schema could read back.
const noComments = "SQLite stores no comment on a table or a column: its catalog keeps a table's " +
	"CREATE statement and nothing beside it, so a comment written into that text would be read " +
	"back as nothing and the next diff would propose it again"

// identityAlwaysUnsupported is why SQLite refuses an always identity: its rowid enforces nothing.
const identityAlwaysUnsupported = "SQLite cannot enforce an always identity: a rowid with " +
	"AUTOINCREMENT keeps any value an insert gives and refuses none, so a column declared to " +
	"assign every value would silently accept one the migration says it must generate. PostgreSQL " +
	"alone enforces always -- here declare the identity by_default, or generate the value yourself"

// identityNotSoleKey is why SQLite refuses an identity that is not a table's whole primary key.
const identityNotSoleKey = "SQLite numbers an identity through its rowid, which a table has exactly " +
	"one of and which must be the table's whole primary key: an identity column is declared " +
	"INTEGER PRIMARY KEY AUTOINCREMENT, and nothing else can carry the counter. Make it the " +
	"table's sole primary-key column, or drop the identity"

// identityNotInt64 is why SQLite refuses an identity narrower than int64: its rowid is always 64-bit.
const identityNotInt64 = "SQLite numbers an identity through its rowid, which is always a 64-bit " +
	"integer: declaring a narrower column INTEGER to reach AUTOINCREMENT would change its type. " +
	"Declare the identity column as int64"

// identityAddColumn is why SQLite refuses adding an identity column to a table that already exists.
const identityAddColumn = "SQLite cannot add an identity column to a table that already exists: a " +
	"rowid alias with AUTOINCREMENT can only be declared in CREATE TABLE, and ALTER TABLE ADD " +
	"COLUMN adds no PRIMARY KEY column at all. Create the identity with the table, or rebuild it"

// commented reports an operation that would write a comment, which this engine has nowhere to keep.
func commented(op ir.Operation) bool {
	switch o := op.(type) {
	case ir.CreateTable:
		return o.Comment != nil || slices.ContainsFunc(o.Columns, func(c ir.Column) bool { return c.Comment != nil })
	case ir.AddColumn:
		return o.Column.Comment != nil
	default:
		return false
	}
}

// refuse builds this driver's refusal to compile an operation, for a reason found in its payload.
func refuse(op ir.Operation, reason string) error {
	return driver.Unsupported(Name, op.Kind(), reason)
}

// rebuildNeeded reports an operation SQLite performs only by rebuilding the whole table.
func rebuildNeeded(op ir.Operation, cannot string) error {
	return driver.NeedsSession(Name, op.Kind(), fmt.Sprintf("SQLite's ALTER TABLE cannot %s -- it "+
		"renames a table, renames a column, adds a column and drops one, and does nothing else. %s",
		cannot, rebuildReason))
}

// checkIdentifier reports why SQLite cannot carry a name, and nothing when it can.
func checkIdentifier(field, name string) string {
	if strings.ContainsRune(name, 0) {
		return fmt.Sprintf("%s %q holds a NUL byte, which ends the statement where it appears: a "+
			"query reaches SQLite as a C string", field, name)
	}

	return ""
}

// checkNamed reports why SQLite cannot carry a table name or the object name beside it.
func checkNamed(table, name string) string {
	if problem := checkIdentifier("table", table); problem != "" {
		return problem
	}

	return checkIdentifier("name", name)
}

// checkColumnNames reports the first column in a list SQLite cannot carry.
func checkColumnNames(field string, columns []string) string {
	for i, column := range columns {
		if problem := checkIdentifier(fmt.Sprintf("%s[%d]", field, i), column); problem != "" {
			return problem
		}
	}

	return ""
}

// checkColumn reports why SQLite cannot carry a column's name, type, or default.
func checkColumn(c ir.Column) string {
	if problem := checkIdentifier("column", c.Name); problem != "" {
		return problem
	}

	field := fmt.Sprintf("column %q", c.Name)

	if problem := checkType(field, c.Type); problem != "" {
		return problem
	}

	if problem := checkDefault(field, c.Default); problem != "" {
		return problem
	}

	if problem := checkGenerated(field, c.Generated); problem != "" {
		return problem
	}

	return checkLabelDefault(field, c.Type, c.Default)
}

// checkCreateIdentity reports why SQLite cannot carry an identity column a create_table declares.
func checkCreateIdentity(op ir.CreateTable) string {
	for _, column := range op.Columns {
		if column.Identity == "" {
			continue
		}

		if problem := identityProblem(column, op.PrimaryKey); problem != "" {
			return problem
		}
	}

	return ""
}

// identityProblem reports why SQLite cannot carry one identity column, given the table's primary key.
func identityProblem(c ir.Column, key []string) string {
	switch {
	case c.Identity == ir.IdentityAlways:
		return identityAlwaysUnsupported
	case c.Type.Kind() != schema.KindInt64:
		return identityNotInt64
	case len(key) != 1 || key[0] != c.Name:
		return identityNotSoleKey
	default:
		return ""
	}
}

// checkGenerated reports engine SQL in a generated column's expression that would not survive being sent.
func checkGenerated(field string, g *ir.Generated) string {
	if g == nil {
		return ""
	}

	return checkVerbatim(field+" generated expression", g.Expression)
}

// checkType reports why SQLite cannot carry a logical type, and nothing when it can.
func checkType(field string, t schema.Type) string {
	if t.Kind() == schema.KindArray {
		return fmt.Sprintf("%s is %s, and SQLite has no array type: every value belongs to one of "+
			"five storage classes and none of them is a list. Holding JSON text in the column "+
			"would make it a different type from the one the migration named", field, t)
	}

	return describeUnmapped(field, t)
}

// describeUnmapped reports a type this driver has no SQLite declaration for.
func describeUnmapped(field string, t schema.Type) string {
	if nativeType(t) != "" {
		return ""
	}

	return fmt.Sprintf("%s is %s, which this driver has no SQLite type for", field, t)
}

// checkDefault reports why SQLite cannot carry a column default, and nothing when it can.
func checkDefault(field string, d *ir.Default) string {
	if d == nil {
		return ""
	}

	if d.Literal != nil {
		return checkLiteral(field, *d.Literal)
	}

	if d.Function == ir.FuncUUID {
		return fmt.Sprintf("%s defaults to uuid(), and SQLite links no UUID function: the "+
			"extension that provides one is not compiled into this library. The hex(randomblob()) "+
			"idiom would write a generator into the schema rather than name one, so this driver "+
			"refuses instead -- generate the value in the application, or use string(36)", field)
	}

	if nativeFunction(d.Function) == "" {
		return fmt.Sprintf("%s defaults to the function %q, which this driver has no SQLite "+
			"spelling for", field, d.Function)
	}

	return ""
}

// checkLiteral reports a default value that would not survive being written into a statement.
func checkLiteral(field, literal string) string {
	if strings.ContainsRune(literal, 0) {
		return fmt.Sprintf("%s defaults to %q, which holds a NUL byte: a default is written into "+
			"the statement rather than bound, and a query reaches SQLite as a C string",
			field, literal)
	}

	return ""
}

// checkLabelDefault reports an enum column defaulting to something that is not one of its labels.
func checkLabelDefault(field string, t schema.Type, d *ir.Default) string {
	labels, isEnum := t.Values()
	if !isEnum || d == nil || d.Literal == nil || slices.Contains(labels, *d.Literal) {
		return ""
	}

	return fmt.Sprintf("%s is %s and defaults to %q, which is not one of its labels: the default "+
		"can never satisfy the constraint the labels compile to, so the column is unusable the "+
		"first time a row relies on it. Declare a label, or leave the column without a default",
		field, t, *d.Literal)
}

// checkVerbatim reports engine SQL this driver embeds that would not survive being sent.
func checkVerbatim(field, sql string) string {
	if strings.ContainsRune(sql, 0) {
		return fmt.Sprintf("%s holds a NUL byte, which ends the statement where it appears: a "+
			"query reaches SQLite as a C string", field)
	}

	return ""
}
