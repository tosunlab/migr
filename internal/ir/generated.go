package ir

import (
	"errors"
	"fmt"
	"strings"
)

// Storage is where a generated column's value is kept: written with the row, or computed on every read.
type Storage string

// The two storages a generated column has.
const (
	// StorageStored computes the value on write and keeps it with the row.
	StorageStored Storage = "stored"
	// StorageVirtual computes the value on every read and keeps nothing.
	StorageVirtual Storage = "virtual"
)

// Generated is how a column's value is computed from the others: an expression in engine SQL, and where it is kept.
type Generated struct {
	Expression string  `json:"expression"`
	Storage    Storage `json:"storage"`
}

// errGeneratedDefault is the refusal of a generated column that also states a default, which no engine accepts.
var errGeneratedDefault = errors.New("a generated column computes its value, so it takes no default")

// Validate reports whether the column says what it computes and where it keeps it.
func (g *Generated) Validate() error {
	if g == nil {
		return nil
	}

	if strings.TrimSpace(g.Expression) == "" {
		return errors.New("generated.expression is required")
	}

	if g.Storage != StorageStored && g.Storage != StorageVirtual {
		return fmt.Errorf("generated.storage %q is neither %q nor %q", g.Storage, StorageStored, StorageVirtual)
	}

	return nil
}

// carriesGenerated reports whether an operation carries a generated column, which irVersion 4 added.
func carriesGenerated(op Operation) bool {
	switch o := op.(type) {
	case CreateTable:
		return generatedAmong(o.Columns)
	case AddColumn:
		return o.Column.Generated != nil
	case DropTable:
		return o.From != nil && generatedAmong(o.From.Columns)
	case DropColumn:
		return o.From != nil && o.From.Generated != nil
	default:
		return false
	}
}

// generatedAmong reports whether any of the columns is generated.
func generatedAmong(columns []Column) bool {
	for _, column := range columns {
		if column.Generated != nil {
			return true
		}
	}

	return false
}
