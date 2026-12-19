package migr

import (
	"errors"
	"fmt"
)

// Identity is how a column numbers itself: by_default keeps a value an insert gives, always refuses one.
type Identity string

// The two identities a column can carry.
const (
	// IdentityByDefault assigns a value to an insert that gives none, and keeps one it is given.
	IdentityByDefault Identity = "by_default"
	// IdentityAlways assigns every value and refuses one an insert gives, which PostgreSQL alone enforces.
	IdentityAlways Identity = "always"
)

// Valid reports whether an identity is one of the two this vocabulary names.
func (i Identity) Valid() bool {
	return i == IdentityByDefault || i == IdentityAlways
}

// numbersItself reports whether a column of this kind can be an identity: the integers alone.
func numbersItself(k TypeKind) bool {
	return k == TypeInt16 || k == TypeInt32 || k == TypeInt64
}

// checkIdentity reports a column whose identity is unknown, or that numbers a column no engine numbers.
func (c Column) checkIdentity() error {
	switch {
	case c.Identity == "":
		return nil
	case !c.Identity.Valid():
		return fmt.Errorf("identity %q is neither %q nor %q", c.Identity, IdentityByDefault, IdentityAlways)
	case !numbersItself(c.Type.Kind()):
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

// carriesIdentity reports whether an operation carries an identity column, as both value and pointer.
func carriesIdentity(op Operation) bool {
	switch o := op.(type) {
	case CreateTable:
		return identityAmong(o.Columns)
	case *CreateTable:
		return o != nil && identityAmong(o.Columns)
	case AddColumn:
		return o.Column.Identity != ""
	case *AddColumn:
		return o != nil && o.Column.Identity != ""
	case DropTable:
		return o.From != nil && identityAmong(o.From.Columns)
	case *DropTable:
		return o != nil && o.From != nil && identityAmong(o.From.Columns)
	case DropColumn:
		return o.From != nil && o.From.Identity != ""
	case *DropColumn:
		return o != nil && o.From != nil && o.From.Identity != ""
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
