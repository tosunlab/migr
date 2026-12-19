package mysql

import "github.com/tosunlab/migr/internal/ir"

// columnDefinition renders one column as CREATE TABLE and ADD COLUMN spell it.
func columnDefinition(c ir.Column) string {
	definition := quote(c.Name) + " " + nativeType(c.Type) + characterSetClause(c.Type)

	definition += generatedClause(c.Generated)

	if !c.Nullable {
		definition += " NOT NULL"
	}

	definition += autoIncrementClause(c.Identity)

	if c.Generated == nil {
		if clause := defaultClause(c); clause != "" {
			definition += " " + clause
		}
	}

	definition += commentClause(c.Comment)

	return definition
}

// autoIncrementClause renders how MySQL numbers an identity column, which it spells AUTO_INCREMENT.
func autoIncrementClause(identity ir.Identity) string {
	if identity == ir.IdentityByDefault {
		return " AUTO_INCREMENT"
	}

	return ""
}

// generatedClause renders how a column is computed, and nothing for one that is written.
func generatedClause(generated *ir.Generated) string {
	if generated == nil {
		return ""
	}

	return " GENERATED ALWAYS AS (" + generated.Expression + ") " + storageKeyword(generated.Storage)
}

// storageKeyword renders where a generated column's value is kept, which MariaDB reads STORED as PERSISTENT's alias.
func storageKeyword(storage ir.Storage) string {
	if storage == ir.StorageVirtual {
		return "VIRTUAL"
	}

	return "STORED"
}

// commentClause renders a column's comment, and nothing where it carries none.
func commentClause(comment *string) string {
	if comment == nil {
		return ""
	}

	return " COMMENT " + quoteLiteral(*comment)
}

// defaultClause renders a column's default, and nothing when it has none.
func defaultClause(c ir.Column) string {
	return renderDefault(c.Default, needsExpressionDefault(c.Type))
}

// renderDefault renders a default clause, parenthesising a literal where MySQL takes no bare one.
func renderDefault(d *ir.Default, expression bool) string {
	if d == nil {
		return ""
	}

	if d.Literal != nil {
		return "DEFAULT " + literalDefault(*d.Literal, expression)
	}

	return "DEFAULT " + nativeFunction(d.Function)
}

// literalDefault renders a literal default, as an expression where MySQL takes no bare one.
func literalDefault(literal string, expression bool) string {
	if expression {
		return "(" + quoteLiteral(literal) + ")"
	}

	return quoteLiteral(literal)
}

// isExpressionDefault reports a column whose default MySQL only accepts as an expression.
func isExpressionDefault(c ir.Column) bool {
	if c.Default == nil {
		return false
	}

	if c.Default.Literal != nil {
		return needsExpressionDefault(c.Type)
	}

	return expressionFunction(c.Default.Function)
}

// nullability renders the clause a redefinition states, which must be stated in both directions.
func nullability(nullable bool) string {
	if nullable {
		return "NULL"
	}

	return "NOT NULL"
}
