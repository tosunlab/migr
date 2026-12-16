package migr

import (
	"errors"
	"fmt"
	"strings"
)

// IndexKey is one part of an index's key: a column, or an expression in the engine's own SQL.
type IndexKey struct {
	// Column is the indexed column, set when this part is a column rather than an expression.
	Column string `json:"column,omitempty"`
	// Expression is the engine's own SQL, set when this part is computed rather than a column.
	Expression string `json:"expression,omitempty"`
}

// Key names a column part of an index key, which an expression index lists among its parts.
func Key(column string) IndexKey {
	return IndexKey{Column: column}
}

// Expr names an expression part of an index key, written in the engine's own SQL.
func Expr(expression string) IndexKey {
	return IndexKey{Expression: expression}
}

// IndexDef is everything an index is besides its name: its key, the rows it covers, and its uniqueness.
type IndexDef struct {
	// Columns names the indexed columns, in order, for an index keyed by plain columns.
	Columns []string `json:"columns,omitempty"`
	// Keys lists the key parts, in order, for an index with an expression in its key.
	Keys []IndexKey `json:"keys,omitempty"`
	// Where is the partial-index predicate in the engine's own SQL, omitted to cover every row.
	Where string `json:"where,omitempty"`
	// Unique makes the index reject duplicates, allowed only alongside keys or where.
	Unique bool `json:"unique,omitempty"`
}

// errPlainUniqueIndex is the refusal of a unique index add_unique already says, which would give it two spellings.
var errPlainUniqueIndex = errors.New("a unique index over plain columns covering every row is " +
	"add_unique; unique belongs on an index only alongside keys or where")

// check reports whether the definition names its key exactly one way, and says the rest legibly.
func (d IndexDef) check() error {
	switch {
	case len(d.Columns) > 0 && len(d.Keys) > 0:
		return errors.New("an index names its key in columns or in keys, not both")
	case len(d.Keys) > 0:
		if err := checkIndexKeys(d.Keys); err != nil {
			return err
		}
	default:
		if err := requireColumns("columns", d.Columns); err != nil {
			return err
		}

		if err := requireDistinctIn("columns", d.Columns); err != nil {
			return err
		}
	}

	if d.Where != "" && strings.TrimSpace(d.Where) == "" {
		return errors.New("where is blank; omit it to cover every row")
	}

	if d.Unique && len(d.Keys) == 0 && d.Where == "" {
		return errPlainUniqueIndex
	}

	return nil
}

// checkIndexKeys reports a key part that is not exactly one thing, and a key with no expression in it.
func checkIndexKeys(keys []IndexKey) error {
	expressions := 0

	for i, key := range keys {
		if key.Column != "" && key.Expression != "" {
			return fmt.Errorf("keys[%d] must name a column or an expression, exactly one", i)
		}

		column, expression := strings.TrimSpace(key.Column) != "", strings.TrimSpace(key.Expression) != ""
		if column == expression {
			return fmt.Errorf("keys[%d] must name a column or an expression, exactly one", i)
		}

		if expression {
			expressions++
		}
	}

	if expressions == 0 {
		return errors.New("keys covers only columns, which is what columns says; keys is for a " +
			"key with an expression in it")
	}

	return nil
}

// extended reports whether the definition uses anything irVersion 4 added: keys, where, or unique.
func (d IndexDef) extended() bool {
	return len(d.Keys) > 0 || d.Where != "" || d.Unique
}

// IndexPrior is what a DropIndex records: an IndexDef, or the ColumnsDef older migrations still spell.
type IndexPrior interface {
	indexDef() IndexDef
}

// indexDef returns the definition itself, which is what a DropIndex records.
func (d IndexDef) indexDef() IndexDef {
	return d
}

// canonicaliseKeys spells a key of only columns as columns, so every index has one spelling.
func canonicaliseKeys(op *AddIndex, keys []IndexKey) {
	for _, key := range keys {
		if key.Expression != "" {
			op.Keys = keys

			return
		}
	}

	for _, key := range keys {
		op.Columns = append(op.Columns, key.Column)
	}
}
