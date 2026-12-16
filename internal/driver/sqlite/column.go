package sqlite

import (
	"strings"

	"github.com/tosunlab/migr/internal/ir"
)

// columnDefinition renders one column as CREATE TABLE and ADD COLUMN both spell it.
func columnDefinition(c ir.Column) string {
	definition := quote(c.Name) + " " + nativeType(c.Type)

	if !c.Nullable {
		definition += " NOT NULL"
	}

	if clause := generatedClause(c.Generated); clause != "" {
		definition += " " + clause
	}

	if clause := defaultClause(c.Default); clause != "" {
		definition += " " + clause
	}

	if clause := labelCheck(c); clause != "" {
		definition += " " + clause
	}

	return definition
}

// generatedClause renders what computes a generated column's value, and nothing when the column is written.
func generatedClause(g *ir.Generated) string {
	if g == nil {
		return ""
	}

	return "GENERATED ALWAYS AS (" + embed(g.Expression) + ") " + storageKeyword(g.Storage)
}

// storageKeyword renders where a generated column keeps its value, as SQLite spells each storage.
func storageKeyword(storage ir.Storage) string {
	if storage == ir.StorageStored {
		return "STORED"
	}

	return "VIRTUAL"
}

// labelCheck renders what holds an enum column to its labels, since SQLite has no enum type.
func labelCheck(c ir.Column) string {
	labels, isEnum := c.Type.Values()
	if !isEnum {
		return ""
	}

	return "CHECK (" + quote(c.Name) + " IN (" + literalList(labels) + "))"
}

// literalList renders label values as the string literals a CHECK compares against.
func literalList(values []string) string {
	quoted := make([]string, len(values))
	for i, value := range values {
		quoted[i] = quoteLiteral(value)
	}

	return strings.Join(quoted, ", ")
}

// defaultClause renders a column's default, and nothing when it has none.
func defaultClause(d *ir.Default) string {
	if d == nil {
		return ""
	}

	if d.Literal != nil {
		return "DEFAULT " + quoteLiteral(*d.Literal)
	}

	return "DEFAULT " + nativeFunction(d.Function)
}

// quoteLiteral renders a value as one string literal, which SQLite coerces to the column's affinity.
func quoteLiteral(v string) string {
	return "'" + strings.ReplaceAll(v, "'", "''") + "'"
}
