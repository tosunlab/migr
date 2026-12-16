package sqlite

import (
	"context"
	"fmt"
	"strings"

	"github.com/tosunlab/migr/internal/schema"
)

// indexed is one index as pragma_index_list answers it, before its key columns are read.
type indexed struct {
	// name is the index's own name, which SQLite generates for a constraint that declared none.
	name string
	// unique reports whether it enforces uniqueness, which is what makes it a constraint here.
	unique bool
	// partial reports whether it covers some rows only, which no operation can express.
	partial bool
}

// A unique index and a unique constraint are one object in this engine -- add_unique compiles to
// CREATE UNIQUE INDEX -- so a unique index over plain columns covering every row is reported as a
// schema.Unique; a unique index that is partial or over an expression is a schema.Index{Unique:true},
// which add_unique cannot stand for. The predicate and an expression key are the engine's own text,
// held only in the CREATE statement sqlite_master records verbatim, so they are scanned from there.
// The index SQLite makes for a primary key is skipped: the key is read from the columns.

// readIndexes reads a table's indexes, reporting each as the shape SQLite built and what it cannot express.
func (c *sqliteConn) readIndexes(ctx context.Context, table string,
) ([]schema.Index, []schema.Unique, []string, error) {
	listed, err := c.listIndexes(ctx, table)
	if err != nil {
		return nil, nil, nil, err
	}

	var (
		indexes []schema.Index
		uniques []schema.Unique
		beyond  []string
	)

	for _, found := range listed {
		index, unreadable, err := c.shapeIndex(ctx, found)
		if err != nil {
			return nil, nil, nil, err
		}

		if unreadable != "" {
			beyond = append(beyond, unreadable)

			continue
		}

		indexes, uniques = fileIndex(indexes, uniques, index)
	}

	return indexes, uniques, beyond, nil
}

// fileIndex files an index under the constraint it stands for, a plain unique index being a schema.Unique.
func fileIndex(indexes []schema.Index, uniques []schema.Unique, index schema.Index,
) ([]schema.Index, []schema.Unique) {
	if index.Unique && len(index.Keys) == 0 && index.Where == "" {
		return indexes, append(uniques, schema.Unique{
			Name: index.Name, Columns: index.Columns, Beyond: index.Beyond,
		})
	}

	return append(indexes, index), uniques
}

// shapeIndex reads one index's key and predicate, as the snapshot element it is or a reason it is none.
func (c *sqliteConn) shapeIndex(ctx context.Context, found indexed) (schema.Index, string, error) {
	parts, err := c.readIndexParts(ctx, found.name)
	if err != nil {
		return schema.Index{}, "", err
	}

	index := schema.Index{Name: found.name, Unique: found.unique, Beyond: marked(partFindings(parts))}

	if !hasExpression(parts) && !found.partial {
		index.Columns = columnNames(parts)

		return index, "", nil
	}

	recorded, err := c.indexSQL(ctx, found.name)
	if err != nil {
		return schema.Index{}, "", err
	}

	keys, where, ok := scanCreateIndex(recorded)
	if !ok || len(keys) != len(parts) || (where != "") != found.partial {
		return schema.Index{}, describeUnscannable(found.name), nil
	}

	index.Where = where
	if hasExpression(parts) {
		index.Keys = keyParts(parts, keys)
	} else {
		index.Columns = columnNames(parts)
	}

	return index, "", nil
}

// partFindings lists what an index's key parts carry that no field holds: descending order or a collation.
func partFindings(parts []indexPart) []string {
	var beyond []string

	descending, collated := false, false
	for _, part := range parts {
		if part.descending && !descending {
			descending = true
			beyond = append(beyond, "it covers at least one part in descending order, which no "+
				"operation can carry")
		}

		if nonBinary(part.collation) && !collated {
			collated = true
			beyond = append(beyond, "it collates at least one part other than BINARY, which no "+
				"operation can carry")
		}
	}

	return beyond
}

// describeUnscannable states an index whose recorded CREATE statement did not read back as the pragmas describe it.
func describeUnscannable(name string) string {
	return fmt.Sprintf("it carries index %q, whose recorded CREATE statement this driver could not "+
		"read a key or predicate from that agrees with the pragmas", name)
}

// listIndexes answers what indexes a table carries, less the one its primary key is.
func (c *sqliteConn) listIndexes(ctx context.Context, table string) ([]indexed, error) {
	rows, err := c.read(ctx, indexListQuery, table)
	if err != nil {
		return nil, err
	}

	listed := make([]indexed, 0, len(rows.Values))

	for _, row := range rows.Values {
		if valueOf(row[2]) == originPrimaryKey {
			continue
		}

		found, err := indexedOf(row)
		if err != nil {
			return nil, fmt.Errorf("%w of table %q: %w", ErrIntrospect, table, err)
		}

		listed = append(listed, found)
	}

	return listed, nil
}

// indexedOf reads one pragma_index_list row back.
func indexedOf(row []*string) (indexed, error) {
	unique, err := pragmaNumber(row[1], "unique")
	if err != nil {
		return indexed{}, err
	}

	partial, err := pragmaNumber(row[3], "partial")
	if err != nil {
		return indexed{}, err
	}

	return indexed{name: valueOf(row[0]), unique: unique == 1, partial: partial == 1}, nil
}

// indexPart is one entry in an index's key, as pragma_index_xinfo answers it in key order.
type indexPart struct {
	// name is the column's own name, empty for an expression entry.
	name string
	// expression reports whether the entry is an expression rather than a column.
	expression bool
	// descending reports whether the key covers it in descending order.
	descending bool
	// collation is the collating sequence the entry uses, BINARY where none was named.
	collation string
}

// readIndexParts reads an index's key entries in order, marking each an expression or a column.
func (c *sqliteConn) readIndexParts(ctx context.Context, index string) ([]indexPart, error) {
	rows, err := c.read(ctx, indexColumnsQuery, index)
	if err != nil {
		return nil, err
	}

	parts := make([]indexPart, 0, len(rows.Values))

	for _, row := range rows.Values {
		at, err := pragmaNumber(row[1], "cid")
		if err != nil {
			return nil, fmt.Errorf("%w of index %q: %w", ErrIntrospect, index, err)
		}

		descending, err := pragmaNumber(row[2], "desc")
		if err != nil {
			return nil, fmt.Errorf("%w of index %q: %w", ErrIntrospect, index, err)
		}

		name := valueOf(row[0])
		parts = append(parts, indexPart{
			name:       name,
			expression: at == expressionColumn || name == "",
			descending: descending == 1,
			collation:  valueOf(row[3]),
		})
	}

	return parts, nil
}

// columnNames renders a key of plain columns as the column list the model holds.
func columnNames(parts []indexPart) []string {
	names := make([]string, 0, len(parts))
	for _, part := range parts {
		names = append(names, part.name)
	}

	return names
}

// keyParts renders a key with expressions, each column by name and each expression by its scanned text.
func keyParts(parts []indexPart, texts []string) []schema.IndexKey {
	keys := make([]schema.IndexKey, len(parts))
	for i, part := range parts {
		if part.expression {
			keys[i] = schema.IndexKey{Expression: texts[i]}

			continue
		}

		keys[i] = schema.IndexKey{Column: part.name}
	}

	return keys
}

// hasExpression reports whether any of an index's key entries is an expression rather than a column.
func hasExpression(parts []indexPart) bool {
	for _, part := range parts {
		if part.expression {
			return true
		}
	}

	return false
}

// nonBinary reports whether a collating sequence is anything other than the default BINARY.
func nonBinary(collation string) bool {
	return collation != "" && !strings.EqualFold(collation, "BINARY")
}

// indexSQL returns the CREATE statement SQLite recorded for an index, which it stores verbatim.
func (c *sqliteConn) indexSQL(ctx context.Context, index string) (string, error) {
	rows, err := c.read(ctx, indexSQLQuery, index)
	if err != nil {
		return "", err
	}

	for _, row := range rows.Values {
		return valueOf(row[0]), nil
	}

	return "", nil
}

// pragma_foreign_key_list answers the referenced table, the columns and both actions, and no name
// whatsoever -- the name exists only inside the recorded CREATE TABLE, which is where it is matched
// from by column list. A reference naming no columns at all is resolved to the parent's own primary
// key, which is what SQLite resolves it to.

// readForeignKeys reads a table's foreign keys, naming each from the definition the pragma cannot.
func (c *sqliteConn) readForeignKeys(ctx context.Context, table string,
	declared []item,
) ([]schema.ForeignKey, []string, error) {
	grouped, order, err := c.groupForeignKeys(ctx, table)
	if err != nil {
		return nil, nil, err
	}

	var (
		keys   []schema.ForeignKey
		beyond []string
	)

	for _, id := range order {
		key, unresolved, err := c.resolveKey(ctx, grouped[id], declared)
		if err != nil {
			return nil, nil, err
		}

		if unresolved != "" {
			beyond = append(beyond, unresolved)

			continue
		}

		keys = append(keys, key)
	}

	return keys, beyond, nil
}

// pairing is one foreign key as the pragma answers it, one row per column pair.
type pairing struct {
	// parent is the table referenced, which may be one this snapshot does not hold.
	parent string
	// columns are the referencing columns, in the order the pragma answered them.
	columns []string
	// referenced are the referenced columns, empty where the reference names none.
	referenced []string
	// onUpdate and onDelete are what the pragma says happens to a referencing row.
	onUpdate, onDelete string
}

// groupForeignKeys collects the pragma's rows into one entry per key, keeping the order it answered.
func (c *sqliteConn) groupForeignKeys(ctx context.Context, table string,
) (map[string]*pairing, []string, error) {
	rows, err := c.read(ctx, foreignKeysQuery, table)
	if err != nil {
		return nil, nil, err
	}

	grouped := make(map[string]*pairing, len(rows.Values))

	var order []string

	for _, row := range rows.Values {
		id := valueOf(row[0])

		if _, started := grouped[id]; !started {
			grouped[id] = &pairing{parent: valueOf(row[1]),
				onUpdate: valueOf(row[4]), onDelete: valueOf(row[5])}
			order = append(order, id)
		}

		grouped[id].columns = append(grouped[id].columns, valueOf(row[2]))

		if referenced := valueOf(row[3]); referenced != "" {
			grouped[id].referenced = append(grouped[id].referenced, referenced)
		}
	}

	return grouped, order, nil
}

// resolveKey turns one grouped pairing into a foreign key, or states why it cannot be one.
func (c *sqliteConn) resolveKey(ctx context.Context, found *pairing,
	declared []item,
) (schema.ForeignKey, string, error) {
	referenced, err := c.referencedColumns(ctx, found)
	if err != nil {
		return schema.ForeignKey{}, "", err
	}

	if len(referenced) != len(found.columns) {
		return schema.ForeignKey{}, fmt.Sprintf("it references %q over %d column(s) and that table "+
			"reports %d to pair them with, which no operation can express", found.parent,
			len(found.columns), len(referenced)), nil
	}

	onDelete, err := referentialAction(found.onDelete)
	if err != nil {
		return schema.ForeignKey{}, "", err
	}

	onUpdate, err := referentialAction(found.onUpdate)
	if err != nil {
		return schema.ForeignKey{}, "", err
	}

	return schema.ForeignKey{
		Name:              foreignKeyName(declared, found.columns),
		Columns:           found.columns,
		ReferencesTable:   found.parent,
		ReferencesColumns: referenced,
		OnDelete:          onDelete,
		OnUpdate:          onUpdate,
		Beyond:            marked(keyFindings(declared, found.columns)),
	}, "", nil
}

// referencedColumns returns the columns a key references, resolving one that names none itself.
func (c *sqliteConn) referencedColumns(ctx context.Context, found *pairing) ([]string, error) {
	if len(found.referenced) > 0 {
		return found.referenced, nil
	}

	_, key, err := c.readColumns(ctx, found.parent, nil)
	if err != nil {
		return nil, err
	}

	resolved := namedKey(key, nil)
	if resolved == nil {
		return nil, nil
	}

	return resolved.Columns, nil
}

// foreignKeyName returns the name the definition gives the key over these columns, where it gives one.
func foreignKeyName(declared []item, columns []string) string {
	for _, found := range declared {
		if found.keyword != keywordForeign {
			continue
		}

		if sameList(declaredKeyColumns(found.text), columns) {
			return found.name
		}
	}

	return ""
}

// keyFindings lists what the key over these columns declares that no operation can carry.
func keyFindings(declared []item, columns []string) []string {
	for _, found := range declared {
		if found.keyword != keywordForeign || !sameList(declaredKeyColumns(found.text), columns) {
			continue
		}

		if declaresWords(found.text, "DEFERRABLE") {
			return []string{"its definition declares DEFERRABLE, which no operation can carry"}
		}
	}

	return nil
}

// sameList reports whether two column lists are the same list in the same order.
func sameList(left, right []string) bool {
	if len(left) != len(right) || len(left) == 0 {
		return false
	}

	for i := range left {
		if !strings.EqualFold(left[i], right[i]) {
			return false
		}
	}

	return true
}
