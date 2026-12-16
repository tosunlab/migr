package postgres

import (
	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// ownedEnumComment marks a type this driver created on a column's behalf, so only its own types are dropped or altered.
const ownedEnumComment = "migr: owned enum"

// enumColumn reports whether a column's own type is an enum, which this driver owns a type for.
func enumColumn(c ir.Column) bool {
	return c.Type.Kind() == schema.KindEnum
}

// enumAmong reports whether any of the columns is an enum column.
func enumAmong(columns []ir.Column) bool {
	for _, c := range columns {
		if enumColumn(c) {
			return true
		}
	}

	return false
}

// isEnumType reports whether a recorded prior type was an enum, which a drop or an alter owns the drop of.
func isEnumType(t *schema.Type) bool {
	return t != nil && t.Kind() == schema.KindEnum
}

// alterTouchesEnum reports whether an alteration changes a column's type to or from an enum, which the plain path cannot.
func alterTouchesEnum(op ir.AlterColumn) bool {
	if op.Type == nil {
		return false
	}

	return op.Type.Kind() == schema.KindEnum || isEnumType(alterFrom(op))
}

// alterFrom returns the prior type an alteration recorded, and nil where it recorded none.
func alterFrom(op ir.AlterColumn) *schema.Type {
	if op.From == nil {
		return nil
	}

	return op.From.Type
}

// needsEnumSession reports the deferral an operation on an enum column needs, performed against the database.
func needsEnumSession(op ir.Operation) error {
	return driver.NeedsSession(Name, op.Kind(), "a column's enum type is owned by this driver and "+
		"created, altered and dropped with the column, which it does against the database")
}
