package ir

import (
	"errors"
	"fmt"
	"strings"
)

// IndexKey is one part of an index's key: a column, or an expression in the engine's own SQL.
type IndexKey struct {
	Column     string `json:"column,omitempty"`
	Expression string `json:"expression,omitempty"`
}

// IndexDef is everything an index is besides its name: its key, the rows it covers, and its uniqueness.
type IndexDef struct {
	Columns []string   `json:"columns,omitempty"`
	Keys    []IndexKey `json:"keys,omitempty"`
	Where   string     `json:"where,omitempty"`
	Unique  bool       `json:"unique,omitempty"`
}

// errPlainUniqueIndex is the refusal of a unique index add_unique already says, which would give it two spellings.
var errPlainUniqueIndex = errors.New("a unique index over plain columns covering every row is " +
	"add_unique; unique belongs on an index only alongside keys or where")

// Validate reports whether the definition names its key exactly one way, and says the rest legibly.
func (d IndexDef) Validate() error {
	switch {
	case len(d.Columns) > 0 && len(d.Keys) > 0:
		return errors.New("an index names its key in columns or in keys, not both")
	case len(d.Keys) > 0:
		if err := validateKeys(d.Keys); err != nil {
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

// validateKeys reports a key part that is not exactly one thing, and a key with no expression in it.
func validateKeys(keys []IndexKey) error {
	expressions := 0

	for i, key := range keys {
		both := key.Column != "" && key.Expression != ""
		neither := strings.TrimSpace(key.Column) == "" && strings.TrimSpace(key.Expression) == ""

		if both || neither {
			return fmt.Errorf("keys[%d] must name a column or an expression, exactly one", i)
		}

		if key.Expression != "" {
			expressions++
		}
	}

	if expressions == 0 {
		return errors.New("keys covers only columns, which is what columns says; keys is for a " +
			"key with an expression in it")
	}

	return nil
}

// Covered names the columns the key covers by name, which an expression part names none of.
func (d IndexDef) Covered() []string {
	if len(d.Keys) == 0 {
		return d.Columns
	}

	var covered []string

	for _, key := range d.Keys {
		if key.Column != "" {
			covered = append(covered, key.Column)
		}
	}

	return covered
}

// extended reports whether the definition uses anything irVersion 4 added: keys, where, or unique.
func (d IndexDef) extended() bool {
	return len(d.Keys) > 0 || d.Where != "" || d.Unique
}
