package ir

import (
	"errors"
	"fmt"

	"github.com/tosunlab/migr/internal/schema"
)

// Identity is how a column numbers itself: by_default keeps a value an insert gives, always refuses one.
type Identity = schema.Identity

// The two identities a column can carry.
const (
	IdentityByDefault = schema.IdentityByDefault
	IdentityAlways    = schema.IdentityAlways
)

// checkIdentity reports a column whose identity is unknown, or that numbers a column no engine numbers.
func checkIdentity(c Column) error {
	switch {
	case c.Identity == "":
		return nil
	case !c.Identity.Valid():
		return fmt.Errorf("identity %q is neither %q nor %q", c.Identity, IdentityByDefault, IdentityAlways)
	case !schema.NumbersItself(c.Type.Kind()):
		return fmt.Errorf("identity numbers an int16, int32 or int64 column, and this one is %s", c.Type)
	case c.Nullable:
		return errors.New("an identity column always holds a value, so it cannot be nullable")
	case c.Default != nil:
		return errors.New("an identity column takes its value from its counter, so it takes no default")
	case c.Generated != nil:
		return errors.New("a column is either generated or an identity, not both")
	}

	return nil
}

// UnfitForIdentity names what an alteration would make of an identity column that no identity can be, or nothing.
func UnfitForIdentity(op AlterColumn) string {
	switch {
	case op.Nullable != nil && *op.Nullable:
		return "an identity always holds a value, so it cannot be made nullable"
	case op.Default != nil:
		return "an identity takes its value from its counter, so it takes no default"
	case op.Type != nil && !schema.NumbersItself(op.Type.Kind()):
		return fmt.Sprintf("an identity numbers an int16, int32 or int64 column, so it cannot become %s", op.Type)
	}

	return ""
}

// carriesIdentity reports whether an operation carries an identity column, which irVersion 4 added.
func carriesIdentity(op Operation) bool {
	switch o := op.(type) {
	case CreateTable:
		return identityAmong(o.Columns)
	case AddColumn:
		return o.Column.Identity != ""
	case DropTable:
		return o.From != nil && identityAmong(o.From.Columns)
	case DropColumn:
		return o.From != nil && o.From.Identity != ""
	default:
		return false
	}
}

// identityAmong reports whether any of the columns is an identity.
func identityAmong(columns []Column) bool {
	for _, column := range columns {
		if column.Identity != "" {
			return true
		}
	}

	return false
}
