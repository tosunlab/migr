package sqlite

import (
	"fmt"
	"slices"
	"strings"

	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/ir"
)

// indent offsets a column definition inside CREATE TABLE.
const indent = "    "

// terminator ends every statement this driver composes, and none that it passes through.
const terminator = ";"

// compile turns one operation into the statements SQLite runs for it.
func compile(op ir.Operation) ([]driver.Statement, error) {
	if op == nil {
		return nil, fmt.Errorf("%s was asked to compile no operation at all", Name)
	}

	if commented(op) {
		return nil, refuse(op, noComments)
	}

	switch o := op.(type) {
	case ir.CreateTable:
		return compileCreateTable(o)
	case ir.DropTable:
		return compileDropTable(o)
	case ir.RenameTable:
		return compileRenameTable(o)
	case ir.AddColumn:
		return compileAddColumn(o)
	case ir.DropColumn:
		return compileDropColumn(o)
	case ir.RenameColumn:
		return compileRenameColumn(o)
	case ir.AlterColumn:
		return nil, rebuildNeeded(o, "change a column's type, nullability, or default")
	case ir.AddIndex:
		return compileAddIndex(o)
	case ir.DropIndex:
		return compileDropIndex(o)
	case ir.AddForeignKey:
		return nil, rebuildNeeded(o, "add a foreign key to a table that already exists")
	case ir.DropForeignKey:
		return nil, rebuildNeeded(o, "drop a foreign key")
	case ir.AddUnique:
		return compileAddUnique(o)
	case ir.DropUnique:
		return compileDropUnique(o)
	case ir.AddCheck:
		return nil, rebuildNeeded(o, "add a check constraint to a table that already exists")
	case ir.DropCheck:
		return nil, rebuildNeeded(o, "drop a check constraint")
	case ir.AddPrimaryKey:
		return nil, rebuildNeeded(o, "add a primary key to a table that already exists")
	case ir.DropPrimaryKey:
		return nil, rebuildNeeded(o, "drop a primary key")
	case ir.CreateView:
		return compileCreateView(o)
	case ir.DropView:
		return compileDropView(o)
	case ir.SetComment:
		return nil, refuse(o, noComments)
	case ir.CreateSequence, ir.DropSequence, ir.AlterSequence:
		return nil, refuse(o, noSequences)
	case ir.CreateExtension, ir.DropExtension:
		return nil, refuse(o, noExtensions)
	case ir.Raw:
		return compileRaw(o)
	case ir.DataCopy:
		return compileDataCopy(o)
	case ir.DataBackfill:
		return compileDataBackfill(o)
	case ir.DataTransform:
		return compileDataTransform(o)
	default:
		return nil, fmt.Errorf("%s has no compiler for %s: adding an operation is the five-part "+
			"change in CLAUDE.md invariant #4, and this driver is one of the five", Name, op.Kind())
	}
}

// one wraps the single statement most operations compile to.
func one(sql string) []driver.Statement {
	return []driver.Statement{{SQL: sql + terminator}}
}

// compileCreateTable renders a table with its columns and, when declared, its primary key.
func compileCreateTable(op ir.CreateTable) ([]driver.Statement, error) {
	if problem := checkCreateTable(op); problem != "" {
		return nil, refuse(op, problem)
	}

	rowidAlias := soleKeyIdentity(op)

	lines := make([]string, 0, len(op.Columns)+1)
	for _, column := range op.Columns {
		if column.Name == rowidAlias {
			lines = append(lines, indent+identityColumn(column))

			continue
		}

		if slices.Contains(op.PrimaryKey, column.Name) {
			column.Nullable = false
		}

		lines = append(lines, indent+columnDefinition(column))
	}

	if len(op.PrimaryKey) > 0 && rowidAlias == "" {
		lines = append(lines, indent+"PRIMARY KEY ("+quoteAll(op.PrimaryKey)+")")
	}

	return one("CREATE TABLE " + quote(op.Table) + " (\n" + strings.Join(lines, ",\n") + "\n)"), nil
}

// soleKeyIdentity names the identity column that is a create_table's whole primary key, where there is one.
func soleKeyIdentity(op ir.CreateTable) string {
	if len(op.PrimaryKey) != 1 {
		return ""
	}

	for _, column := range op.Columns {
		if column.Name == op.PrimaryKey[0] && column.Identity == ir.IdentityByDefault {
			return column.Name
		}
	}

	return ""
}

// identityColumn renders an identity by_default column as SQLite's rowid alias, whose counter never reuses an id.
func identityColumn(c ir.Column) string {
	return quote(c.Name) + " INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL"
}

// checkCreateTable reports why SQLite cannot create a table as the operation declares it.
func checkCreateTable(op ir.CreateTable) string {
	if problem := checkIdentifier("table", op.Table); problem != "" {
		return problem
	}

	for _, column := range op.Columns {
		if problem := checkColumn(column); problem != "" {
			return problem
		}
	}

	if problem := checkCreateIdentity(op); problem != "" {
		return problem
	}

	return checkColumnNames("primary_key", op.PrimaryKey)
}

// compileDropTable renders a table drop, which fails rather than cascading to what depends on it.
func compileDropTable(op ir.DropTable) ([]driver.Statement, error) {
	if problem := checkIdentifier("table", op.Table); problem != "" {
		return nil, refuse(op, problem)
	}

	return one("DROP TABLE " + quote(op.Table)), nil
}

// compileRenameTable renders a table rename, which SQLite follows into every reference to it.
func compileRenameTable(op ir.RenameTable) ([]driver.Statement, error) {
	if problem := checkRename(op.From, op.To); problem != "" {
		return nil, refuse(op, problem)
	}

	return one("ALTER TABLE " + quote(op.From) + " RENAME TO " + quote(op.To)), nil
}

// checkRename reports why SQLite cannot carry either side of a rename.
func checkRename(from, to string) string {
	if problem := checkIdentifier("from", from); problem != "" {
		return problem
	}

	return checkIdentifier("to", to)
}

// compileAddColumn renders a column added to a table that already exists.
func compileAddColumn(op ir.AddColumn) ([]driver.Statement, error) {
	if problem := checkIdentifier("table", op.Table); problem != "" {
		return nil, refuse(op, problem)
	}

	if problem := checkColumn(op.Column); problem != "" {
		return nil, refuse(op, problem)
	}

	if op.Column.Identity != "" {
		return nil, refuse(op, identityAddColumn)
	}

	if storedGenerated(op) {
		return nil, rebuildNeeded(op, "add a stored generated column")
	}

	return one("ALTER TABLE " + quote(op.Table) + " ADD COLUMN " + columnDefinition(op.Column)), nil
}

// storedGenerated reports whether an operation adds a stored generated column, which SQLite's ALTER TABLE cannot.
func storedGenerated(op ir.Operation) bool {
	add, adds := op.(ir.AddColumn)

	return adds && add.Column.Generated != nil && add.Column.Generated.Storage == ir.StorageStored
}

// compileDropColumn renders a column drop, which takes the data in it.
func compileDropColumn(op ir.DropColumn) ([]driver.Statement, error) {
	if problem := checkTableColumn(op.Table, op.Column); problem != "" {
		return nil, refuse(op, problem)
	}

	return one("ALTER TABLE " + quote(op.Table) + " DROP COLUMN " + quote(op.Column)), nil
}

// checkTableColumn reports why SQLite cannot carry a table name or the column beside it.
func checkTableColumn(table, column string) string {
	if problem := checkIdentifier("table", table); problem != "" {
		return problem
	}

	return checkIdentifier("column", column)
}

// compileRenameColumn renders a column rename, which preserves the data in it.
func compileRenameColumn(op ir.RenameColumn) ([]driver.Statement, error) {
	if problem := checkIdentifier("table", op.Table); problem != "" {
		return nil, refuse(op, problem)
	}

	if problem := checkRename(op.From, op.To); problem != "" {
		return nil, refuse(op, problem)
	}

	return one("ALTER TABLE " + quote(op.Table) + " RENAME COLUMN " +
		quote(op.From) + " TO " + quote(op.To)), nil
}

// compileAddIndex renders an index, partial or over expressions, which blocks the writer while it builds.
func compileAddIndex(op ir.AddIndex) ([]driver.Statement, error) {
	if problem := checkIndex(op.Table, op.Name, op.Def()); problem != "" {
		return nil, refuse(op, problem)
	}

	return one(createIndex(op.Name, op.Table, op.Def())), nil
}

// createIndex renders a CREATE INDEX for a definition's uniqueness, key, and the rows it covers.
func createIndex(name, table string, def ir.IndexDef) string {
	keyword := "CREATE INDEX "
	if def.Unique {
		keyword = "CREATE UNIQUE INDEX "
	}

	sql := keyword + quote(name) + " ON " + quote(table) + " (" + indexKey(def) + ")"
	if def.Where != "" {
		sql += " WHERE " + embed(def.Where)
	}

	return sql
}

// indexKey renders a definition's key as the parenthesized list CREATE INDEX takes, columns quoted and expressions verbatim.
func indexKey(def ir.IndexDef) string {
	if len(def.Keys) == 0 {
		return quoteAll(def.Columns)
	}

	parts := make([]string, len(def.Keys))
	for i, key := range def.Keys {
		if key.Column != "" {
			parts[i] = quote(key.Column)

			continue
		}

		parts[i] = embed(key.Expression)
	}

	return strings.Join(parts, ", ")
}

// checkIndex reports why SQLite cannot carry an index's name, its key, or the rows it covers.
func checkIndex(table, name string, def ir.IndexDef) string {
	if problem := checkNamed(table, name); problem != "" {
		return problem
	}

	if len(def.Keys) == 0 {
		if problem := checkColumnNames("columns", def.Columns); problem != "" {
			return problem
		}
	} else if problem := checkKeys(def.Keys); problem != "" {
		return problem
	}

	return checkVerbatim("where", def.Where)
}

// checkKeys reports why SQLite cannot carry one of an index key's parts, column or expression.
func checkKeys(keys []ir.IndexKey) string {
	for i, key := range keys {
		field := fmt.Sprintf("keys[%d]", i)
		if key.Column != "" {
			if problem := checkIdentifier(field, key.Column); problem != "" {
				return problem
			}

			continue
		}

		if problem := checkVerbatim(field, key.Expression); problem != "" {
			return problem
		}
	}

	return ""
}

// checkNamedColumns reports why SQLite cannot carry a named object over a table's columns.
func checkNamedColumns(table, name string, columns []string) string {
	if problem := checkNamed(table, name); problem != "" {
		return problem
	}

	return checkColumnNames("columns", columns)
}

// compileDropIndex renders an index drop, which needs no table: SQLite indexes are database-scoped.
func compileDropIndex(op ir.DropIndex) ([]driver.Statement, error) {
	if problem := checkIdentifier("name", op.Name); problem != "" {
		return nil, refuse(op, problem)
	}

	return one("DROP INDEX " + quote(op.Name)), nil
}

// compileAddUnique renders the unique index a UNIQUE constraint is in SQLite.
func compileAddUnique(op ir.AddUnique) ([]driver.Statement, error) {
	if problem := checkNamedColumns(op.Table, op.Name, op.Columns); problem != "" {
		return nil, refuse(op, problem)
	}

	return one("CREATE UNIQUE INDEX " + quote(op.Name) + " ON " + quote(op.Table) +
		" (" + quoteAll(op.Columns) + ")"), nil
}

// compileDropUnique renders the index drop that undoes what compileAddUnique created.
func compileDropUnique(op ir.DropUnique) ([]driver.Statement, error) {
	if problem := checkIdentifier("name", op.Name); problem != "" {
		return nil, refuse(op, problem)
	}

	return one("DROP INDEX " + quote(op.Name)), nil
}

// compileCreateView renders a view over a query that is engine SQL, embedded as written.
func compileCreateView(op ir.CreateView) ([]driver.Statement, error) {
	if problem := checkIdentifier("view", op.View); problem != "" {
		return nil, refuse(op, problem)
	}

	if problem := checkVerbatim("query", op.Query); problem != "" {
		return nil, refuse(op, problem)
	}

	created := one("CREATE VIEW " + quote(op.View) + " AS " + embed(op.Query))
	if !op.OrReplace {
		return created, nil
	}

	return append(one("DROP VIEW IF EXISTS "+quote(op.View)), created...), nil
}

// embed trims the terminator off a fragment being written into the middle of a statement.
func embed(query string) string {
	return strings.TrimRight(query, " \t\r\n"+terminator)
}

// compileDropView renders a view drop, which discards a definition rather than any row.
func compileDropView(op ir.DropView) ([]driver.Statement, error) {
	if problem := checkIdentifier("view", op.View); problem != "" {
		return nil, refuse(op, problem)
	}

	return one("DROP VIEW " + quote(op.View)), nil
}

// compileRaw passes SQL through untouched, and only for the engine the operation names.
func compileRaw(op ir.Raw) ([]driver.Statement, error) {
	if problem := checkRaw(op); problem != "" {
		return nil, refuse(op, problem)
	}

	return []driver.Statement{{SQL: op.SQL, NoTransaction: op.NoTransaction}}, nil
}

// checkRaw reports SQL addressed to another engine, or SQL that would run nothing.
func checkRaw(op ir.Raw) string {
	if op.Driver != Name {
		return fmt.Sprintf("this raw statement is addressed to %q and nothing makes it portable, "+
			"so only that engine may run it", op.Driver)
	}

	if strings.TrimSpace(op.SQL) == "" {
		return "it carries no SQL, so it would report success while running nothing"
	}

	return checkVerbatim("sql", op.SQL)
}
