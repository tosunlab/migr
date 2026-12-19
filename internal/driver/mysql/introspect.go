package mysql

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/tosunlab/migr/internal/history"
	"github.com/tosunlab/migr/internal/schema"
)

// The reads one snapshot is built from, each over the database this session's DSN named.
//
// DATABASE() rather than a stored name, since that is the one namespace a session has. The bound
// parameters are the tables migr records its own runs, seeds and checkpoints in, folded the way the
// catalog holds them -- a differ would otherwise propose dropping them.
const (
	tableQuery = "SELECT TABLE_NAME, TABLE_TYPE, coalesce(TABLE_COLLATION, ''), " +
		"coalesce(TABLE_COMMENT, '') " +
		"FROM information_schema.TABLES " +
		"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME NOT IN (?, ?, ?, ?, ?, ?, ?, ?) ORDER BY TABLE_NAME"

	viewQuery = "SELECT TABLE_NAME, VIEW_DEFINITION FROM information_schema.VIEWS " +
		"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME NOT IN (?, ?, ?, ?, ?, ?, ?, ?)"

	columnsQuery = "SELECT c.TABLE_NAME, c.COLUMN_NAME, c.COLUMN_TYPE, c.IS_NULLABLE, " +
		"c.COLUMN_DEFAULT, c.EXTRA, coalesce(c.COLLATION_NAME, ''), coalesce(c.COLUMN_COMMENT, ''), " +
		"coalesce(c.GENERATION_EXPRESSION, '') " +
		"FROM information_schema.COLUMNS c " +
		"JOIN information_schema.TABLES t ON t.TABLE_SCHEMA = c.TABLE_SCHEMA " +
		"AND t.TABLE_NAME = c.TABLE_NAME " +
		"WHERE c.TABLE_SCHEMA = DATABASE() AND t.TABLE_TYPE = 'BASE TABLE' AND c.TABLE_NAME NOT IN (?, ?, ?, ?, ?, ?, ?, ?) " +
		"ORDER BY c.TABLE_NAME, c.ORDINAL_POSITION"

	keysQuery = "SELECT k.TABLE_NAME, k.CONSTRAINT_NAME, t.CONSTRAINT_TYPE, k.COLUMN_NAME, " +
		"coalesce(k.REFERENCED_TABLE_NAME, ''), coalesce(k.REFERENCED_COLUMN_NAME, ''), " +
		"coalesce(r.DELETE_RULE, ''), coalesce(r.UPDATE_RULE, '') " +
		"FROM information_schema.KEY_COLUMN_USAGE k " +
		"JOIN information_schema.TABLE_CONSTRAINTS t ON t.TABLE_SCHEMA = k.TABLE_SCHEMA " +
		"AND t.TABLE_NAME = k.TABLE_NAME AND t.CONSTRAINT_NAME = k.CONSTRAINT_NAME " +
		"LEFT JOIN information_schema.REFERENTIAL_CONSTRAINTS r " +
		"ON r.CONSTRAINT_SCHEMA = k.TABLE_SCHEMA AND r.TABLE_NAME = k.TABLE_NAME " +
		"AND r.CONSTRAINT_NAME = k.CONSTRAINT_NAME " +
		"WHERE k.TABLE_SCHEMA = DATABASE() AND k.TABLE_NAME NOT IN (?, ?, ?, ?, ?, ?, ?, ?) " +
		"ORDER BY k.TABLE_NAME, k.CONSTRAINT_NAME, k.ORDINAL_POSITION"

	indexesWithExpression = "SELECT TABLE_NAME, INDEX_NAME, coalesce(COLUMN_NAME, ''), NON_UNIQUE, " +
		"coalesce(COLLATION, ''), coalesce(SUB_PART, 0), coalesce(EXPRESSION, '') " +
		"FROM information_schema.STATISTICS " +
		"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME NOT IN (?, ?, ?, ?, ?, ?, ?, ?) " +
		"ORDER BY TABLE_NAME, INDEX_NAME, SEQ_IN_INDEX"

	indexesWithoutExpression = "SELECT TABLE_NAME, INDEX_NAME, coalesce(COLUMN_NAME, ''), NON_UNIQUE, " +
		"coalesce(COLLATION, ''), coalesce(SUB_PART, 0), '' " +
		"FROM information_schema.STATISTICS " +
		"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME NOT IN (?, ?, ?, ?, ?, ?, ?, ?) " +
		"ORDER BY TABLE_NAME, INDEX_NAME, SEQ_IN_INDEX"
)

// The two spellings of the check probe, because only one variant records what table a check is on.
//
// information_schema.CHECK_CONSTRAINTS has no TABLE_NAME column on MySQL, so the table comes from
// TABLE_CONSTRAINTS there; MariaDB has it and has no TABLE_CONSTRAINTS.ENFORCED. Measured on 8.0
// and 11.4 -- the other spelling is error 1054 on each.
const (
	mysqlChecksQuery = "SELECT t.TABLE_NAME, c.CONSTRAINT_NAME, c.CHECK_CLAUSE, t.ENFORCED " +
		"FROM information_schema.CHECK_CONSTRAINTS c " +
		"JOIN information_schema.TABLE_CONSTRAINTS t " +
		"ON t.CONSTRAINT_SCHEMA = c.CONSTRAINT_SCHEMA AND t.CONSTRAINT_NAME = c.CONSTRAINT_NAME " +
		"WHERE c.CONSTRAINT_SCHEMA = DATABASE() AND t.TABLE_NAME NOT IN (?, ?, ?, ?, ?, ?, ?, ?) " +
		"ORDER BY t.TABLE_NAME, c.CONSTRAINT_NAME"

	mariaChecksQuery = "SELECT TABLE_NAME, CONSTRAINT_NAME, CHECK_CLAUSE, 'YES' " +
		"FROM information_schema.CHECK_CONSTRAINTS " +
		"WHERE CONSTRAINT_SCHEMA = DATABASE() AND TABLE_NAME NOT IN (?, ?, ?, ?, ?, ?, ?, ?) " +
		"ORDER BY TABLE_NAME, CONSTRAINT_NAME"
)

// The catalog's own words for what it answers, each of which decides a branch.
const (
	baseTable        = "BASE TABLE"
	primaryIndex     = "PRIMARY"
	constraintUnique = "UNIQUE"
	constraintKey    = "FOREIGN KEY"
	descendingOrder  = "D"
	notEnforced      = "NO"
	sequenceType     = "SEQUENCE"
)

// autoIncrementExtra is what information_schema puts in a column's EXTRA where it numbers itself.
const autoIncrementExtra = "auto_increment"

// Introspect reads this session's own database back, less the table migr records its own runs in.
func (c *mysqlConn) Introspect(ctx context.Context) (*schema.Snapshot, error) {
	read, err := c.readCatalog(ctx)
	if err != nil {
		return nil, err
	}

	snapshot := read.assemble()

	if err := snapshot.Validate(); err != nil {
		return nil, fmt.Errorf("%w: this driver read a snapshot it cannot stand behind: %w",
			ErrIntrospect, err)
	}

	return snapshot, nil
}

// catalog is everything the probes answered, keyed the way the assembly needs it.
type catalog struct {
	// tables are the base tables and views this database holds, in the order names sort.
	tables []tableRow
	// views are the bodies, keyed on the view that has one.
	views map[string]string
	// columns are each table's columns, in declaration order.
	columns map[string][]schema.Column
	// keys are each table's primary key, unique constraints and foreign keys.
	keys map[string]*constrained
	// checks are each table's check constraints, less any absorbed into a column's type.
	checks map[string][]schema.Check
	// indexes are each table's indexes, less the ones a constraint already stands for.
	indexes map[string]*carried
	// sequences are the stand-alone counters the database holds beside its tables, MariaDB's alone.
	sequences []schema.Sequence
}

// tableRow is one row of the relation probe, which is a base table or a view.
type tableRow struct {
	// name is the object's own name, as the catalog holds it.
	name string
	// kind is what the catalog calls it: a base table or a view.
	kind string
	// collation is the table's own default, which is what a column's own is compared against.
	collation string
	// comment is the table's own comment, empty where it carries none.
	comment string
}

// readCatalog runs every probe this snapshot is built from, in the order the assembly needs them.
func (c *mysqlConn) readCatalog(ctx context.Context) (*catalog, error) {
	read := &catalog{}

	var err error

	if read.tables, err = c.readTables(ctx); err != nil {
		return nil, err
	}

	if read.views, err = c.readViews(ctx); err != nil {
		return nil, err
	}

	absorbed, checks, err := c.readChecks(ctx)
	if err != nil {
		return nil, err
	}

	read.checks = checks

	if read.columns, err = c.readColumns(ctx, read.tables, absorbed); err != nil {
		return nil, err
	}

	if read.keys, err = c.readKeys(ctx); err != nil {
		return nil, err
	}

	if read.indexes, err = c.readIndexes(ctx, read.keys); err != nil {
		return nil, err
	}

	read.sequences, err = c.readSequences(ctx, read.tables)

	return read, err
}

// assemble joins what the probes answered into one snapshot, in the order names sort.
func (r *catalog) assemble() *schema.Snapshot {
	snapshot := &schema.Snapshot{Sequences: r.sequences}

	for _, found := range r.tables {
		switch found.kind {
		case baseTable:
			snapshot.Tables = append(snapshot.Tables, r.tableOf(found))
		case sequenceType:
			continue
		default:
			snapshot.Views = append(snapshot.Views,
				schema.View{Name: found.name, Query: r.views[found.name]})
		}
	}

	return snapshot
}

// tableOf joins one table's columns, constraints and indexes into the table they describe.
func (r *catalog) tableOf(found tableRow) schema.Table {
	table := schema.Table{
		Name:    found.name,
		Comment: found.comment,
		Columns: r.columns[found.name],
		Checks:  r.checks[found.name],
	}

	var findings []string

	if holds := r.keys[found.name]; holds != nil {
		table.PrimaryKey, table.Uniques, table.ForeignKeys = holds.key, holds.uniques, holds.keys
		findings = append(findings, holds.beyond...)
	}

	if carries := r.indexes[found.name]; carries != nil {
		table.Indexes = carries.indexes
		table.Uniques = append(table.Uniques, carries.uniques...)
		findings = append(findings, carries.beyond...)
	}

	table.Beyond = marked(findings)

	return table
}

// marked returns the one marker a set of findings makes, and nothing at all where there are none.
func marked(findings []string) *schema.Unrepresented {
	if len(findings) == 0 {
		return nil
	}

	return &schema.Unrepresented{Detail: strings.Join(findings, "; ")}
}

// readTables lists the base tables and views this database holds, in the order names sort.
func (c *mysqlConn) readTables(ctx context.Context) ([]tableRow, error) {
	rows, err := c.probe(ctx, tableQuery)
	if err != nil {
		return nil, err
	}

	defer rows.Close()

	var found []tableRow

	for rows.Next() {
		var one tableRow

		if err := rows.Scan(&one.name, &one.kind, &one.collation, &one.comment); err != nil {
			return nil, c.failedProbe("the tables", err)
		}

		found = append(found, one)
	}

	return found, c.finished(rows, "the tables")
}

// readViews reads every view's body, which this engine qualifies with the database's own name.
func (c *mysqlConn) readViews(ctx context.Context) (map[string]string, error) {
	rows, err := c.probe(ctx, viewQuery)
	if err != nil {
		return nil, err
	}

	defer rows.Close()

	bodies := make(map[string]string)

	for rows.Next() {
		var name, body string

		if err := rows.Scan(&name, &body); err != nil {
			return nil, c.failedProbe("the views", err)
		}

		bodies[name] = body
	}

	return bodies, c.finished(rows, "the views")
}

// readColumns reads every base table's columns, resolving a json column MariaDB spells otherwise.
func (c *mysqlConn) readColumns(ctx context.Context, tables []tableRow,
	absorbed map[string]bool,
) (map[string][]schema.Column, error) {
	rows, err := c.probe(ctx, columnsQuery)
	if err != nil {
		return nil, err
	}

	defer rows.Close()

	collations := tableCollations(tables)
	held := make(map[string][]schema.Column)

	for rows.Next() {
		table, column, err := c.readColumnRow(rows, collations, absorbed)
		if err != nil {
			return nil, err
		}

		held[table] = append(held[table], column)
	}

	return held, c.finished(rows, "the columns")
}

// tableCollations keys each table's own default collation, which a column's own is compared against.
func tableCollations(tables []tableRow) map[string]string {
	collations := make(map[string]string, len(tables))
	for _, found := range tables {
		collations[found.name] = found.collation
	}

	return collations
}

// readColumnRow reads one catalog row back as a column, marking what no operation can express.
func (c *mysqlConn) readColumnRow(rows *sql.Rows, collations map[string]string,
	absorbed map[string]bool,
) (string, schema.Column, error) {
	var (
		table, name, native, nullable, extra, collation, comment, expression string
		recorded                                                             *string
	)

	if err := rows.Scan(&table, &name, &native, &nullable, &recorded, &extra,
		&collation, &comment, &expression); err != nil {
		return "", schema.Column{}, c.failedProbe("the columns", err)
	}

	typed, err := columnType(native, absorbed[table+"\x00"+name])
	if err != nil {
		return "", schema.Column{}, fmt.Errorf("%w: column %q of table %q: %w",
			ErrIntrospect, name, table, err)
	}

	generated, finding := generatedOf(extra, expression, c.version.Variant())
	identity, markAuto := identityOf(extra, typed)

	return table, schema.Column{
		Name:      name,
		Type:      typed,
		Nullable:  nullable == nullableYes,
		Default:   columnDefault(recorded, extra, c.version.Variant()),
		Comment:   comment,
		Generated: generated,
		Identity:  identity,
		Beyond:    marked(columnFindings(collation, collations[table], finding, markAuto)),
	}, nil
}

// identityOf reads a self-numbering integer column as BY DEFAULT, and asks for any other self-numbering column (a float, double or decimal MySQL also numbers) to be marked, since no identity the IR carries fits it.
func identityOf(extra string, t schema.ColumnType) (schema.Identity, bool) {
	if !strings.Contains(strings.ToLower(extra), autoIncrementExtra) {
		return "", false
	}

	if logical, ok := t.Logical(); ok && schema.NumbersItself(logical.Kind()) {
		return schema.IdentityByDefault, false
	}

	return "", true
}

// generatedOf reports how the catalog computes a column, unescaping only MySQL's text and marking either engine's backslash as unreproducible.
func generatedOf(extra, expression string, variant Variant) (*schema.Generated, string) {
	stored := strings.Contains(extra, "STORED GENERATED")
	if !stored && !strings.Contains(extra, "VIRTUAL GENERATED") {
		return nil, ""
	}

	text := expression
	if variant != MariaDB {
		text = unescapeExpression(expression)
	}

	if strings.Contains(text, "\\") {
		return nil, "this server records it as a generated column whose expression this driver " +
			"cannot spell back faithfully: " + expression
	}

	return &schema.Generated{Expression: text, Stored: stored}, ""
}

// A collation is reported only where it differs from the table's own: every text column on this
// engine has one, inherited from the table, so marking all of them would make a varchar column
// compare unequal to the same column on another engine for a reason nobody declared.

// columnFindings lists what one column carries that no operation can express.
func columnFindings(collation, table, generated string, markAuto bool) []string {
	var findings []string

	if generated != "" {
		findings = append(findings, generated)
	}

	if markAuto {
		findings = append(findings, "this server records it as AUTO_INCREMENT on a column that is "+
			"not an integer, which no operation can carry: an identity numbers an int16, int32 or "+
			"int64 column")
	}

	if collation != "" && collation != table {
		findings = append(findings, "it declares the collation "+collation+
			", which differs from its table's own and which no operation can carry")
	}

	return findings
}

// probe runs one of this file's reads, inside this session's transaction when it has one open.
func (c *mysqlConn) probe(ctx context.Context, query string) (*sql.Rows, error) {
	rows, err := c.runner().QueryContext(ctx, query, c.owned()...)
	if err != nil {
		return nil, c.failedProbe("the catalog", err)
	}

	return rows, nil
}

// finished reports a read that ended in a failure rather than at the end of its rows.
func (c *mysqlConn) finished(rows *sql.Rows, what string) error {
	if err := rows.Err(); err != nil {
		return c.failedProbe(what, err)
	}

	return nil
}

// failedProbe names what this driver was reading when the server stopped answering.
func (c *mysqlConn) failedProbe(what string, err error) error {
	return fmt.Errorf("%w: reading %s of database %q: %w", ErrIntrospect, what, c.database, err)
}

// owned is every table migr keeps for this session's migrations and seeds, as this server stores the names.
func (c *mysqlConn) owned() []any {
	var names []any
	for _, name := range slices.Concat(history.Owned(c.table), history.Owned(c.seeds)) {
		names = append(names, storedName(name, c.folding))
	}

	return names
}
