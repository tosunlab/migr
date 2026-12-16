package migr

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

// Generated is how a column's value is computed from the others: engine SQL, and where it is kept.
type Generated struct {
	// Expression is the engine SQL the value is computed by, embedded verbatim.
	Expression string `json:"expression"`
	// Storage is where the value is kept, stored with the row or computed on every read.
	Storage Storage `json:"storage"`
}

// errGeneratedDefault is the refusal of a generated column that also states a default, which no engine accepts.
var errGeneratedDefault = errors.New("a generated column computes its value, so it takes no default")

// check reports whether the column says what it computes and where it keeps it.
func (g *Generated) check() error {
	if g == nil {
		return nil
	}

	if strings.TrimSpace(g.Expression) == "" {
		return errors.New("generated.expression is required")
	}

	if g.Storage != StorageStored && g.Storage != StorageVirtual {
		return fmt.Errorf("generated.storage %q is neither %q nor %q", g.Storage, StorageStored,
			StorageVirtual)
	}

	return nil
}

// carriesGenerated reports whether an operation carries a generated column, as both value and pointer.
func carriesGenerated(op Operation) bool {
	switch o := op.(type) {
	case CreateTable:
		return generatedAmong(o.Columns)
	case *CreateTable:
		return o != nil && generatedAmong(o.Columns)
	case AddColumn:
		return o.Column.Generated != nil
	case *AddColumn:
		return o != nil && o.Column.Generated != nil
	case DropTable:
		return o.From != nil && generatedAmong(o.From.Columns)
	case *DropTable:
		return o != nil && o.From != nil && generatedAmong(o.From.Columns)
	case DropColumn:
		return o.From != nil && o.From.Generated != nil
	case *DropColumn:
		return o != nil && o.From != nil && o.From.Generated != nil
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
