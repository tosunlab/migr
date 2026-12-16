//go:build integration

package mysql

import (
	"errors"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// indexShapeCase is one partial or expression index and what it must read back as where it is built.
type indexShapeCase struct {
	op      ir.AddIndex
	keyed   bool
	partial bool
	unique  bool
}

// indexShapeCases are the four shapes irVersion 4 added, each over the shaped table's two columns.
func indexShapeCases(table string) map[string]indexShapeCase {
	return map[string]indexShapeCase{
		"partial": {op: ir.AddIndex{Table: table, Name: "ix_live", Columns: []string{"label"},
			Where: "label IS NOT NULL"}, partial: true},
		"expression": {op: ir.AddIndex{Table: table, Name: "ix_lower",
			Keys: []ir.IndexKey{{Column: "id"}, {Expression: "lower(label)"}}}, keyed: true},
		"unique_partial": {op: ir.AddIndex{Table: table, Name: "uq_live",
			Columns: []string{"label"}, Where: "label IS NOT NULL", Unique: true},
			partial: true, unique: true},
		"unique_expression": {op: ir.AddIndex{Table: table, Name: "uq_lower",
			Keys: []ir.IndexKey{{Expression: "lower(label)"}}, Unique: true}, keyed: true, unique: true},
	}
}

func TestEveryIndexShapeBuildsWhereDeclaredAndIsRefusedWhereNot(t *testing.T) {
	eachServer(t, func(t *testing.T, s server, c *mysqlConn) {
		table := uniqueName(t) + "_sx"

		dropLater(t, c, table)
		drop(t.Context(), c, table)

		apply(t, c, ir.CreateTable{Table: table, Columns: []ir.Column{
			{Name: "id", Type: liveType(t, "int64")},
			{Name: "label", Type: liveType(t, "string(64)"), Nullable: true},
		}, PrimaryKey: []string{"id"}})

		for name, shape := range indexShapeCases(table) {
			t.Run(name, func(t *testing.T) {
				if c.Capabilities().Resolve(shape.op).Allowed() {
					checkIndexShapeBuilds(t, c, table, shape)

					return
				}

				checkIndexShapeRefused(t, c, shape)
			})
		}
	})
}

// checkIndexShapeBuilds builds a shape, reads it back, and rebuilds it from the text the engine returned.
func checkIndexShapeBuilds(t *testing.T, c *mysqlConn, table string, shape indexShapeCase) {
	t.Helper()

	applyOps(t, c, ir.Operations{shape.op})

	index := indexNamed(t, tableIn(t, introspect(t, c), table), shape.op.Name)
	checkIndexShapeRead(t, shape, index)

	drop := ir.DropIndex{Table: table, Name: shape.op.Name, From: &ir.IndexDef{
		Columns: index.Columns, Keys: irKeys(index.Keys), Where: index.Where, Unique: index.Unique}}
	applyOps(t, c, ir.Operations{drop})

	rebuilt, err := drop.Reverse()
	if err != nil {
		t.Fatalf("deriving the inverse of dropping the index: %v", err)
	}

	applyOps(t, c, ir.Operations{rebuilt})

	again := indexNamed(t, tableIn(t, introspect(t, c), table), shape.op.Name)
	if !again.Equal(index) {
		t.Errorf("the index rebuilt from its recorded definition read back as %+v, want %+v",
			again, index)
	}
}

// checkIndexShapeRead asserts the engine read an index back carrying the shape it was built with.
func checkIndexShapeRead(t *testing.T, shape indexShapeCase, index schema.Index) {
	t.Helper()

	if index.Beyond != nil {
		t.Errorf("the index is marked beyond %q, and its shape is representable", index.Beyond.Detail)
	}

	if (len(index.Keys) > 0) != shape.keyed {
		t.Errorf("the index read back keys %+v, and keyed is %v", index.Keys, shape.keyed)
	}

	if (index.Where != "") != shape.partial {
		t.Errorf("the index read back where %q, and partial is %v", index.Where, shape.partial)
	}

	if index.Unique != shape.unique {
		t.Errorf("the index read back unique %v, want %v", index.Unique, shape.unique)
	}

	if shape.keyed {
		checkExpressionText(t, index)
	}
}

// checkExpressionText asserts MySQL returned the expression as its own backtick-quoted spelling.
func checkExpressionText(t *testing.T, index schema.Index) {
	t.Helper()

	for _, key := range index.Keys {
		if key.Expression == "" {
			continue
		}

		if !strings.Contains(key.Expression, "lower(") || !strings.Contains(key.Expression, "`label`") {
			t.Errorf("the expression read back as %q, not the engine's own spelling of lower(label)",
				key.Expression)
		}
	}
}

// checkIndexShapeRefused asserts a shape the verdict refuses also fails to compile, the two agreeing.
func checkIndexShapeRefused(t *testing.T, c *mysqlConn, shape indexShapeCase) {
	t.Helper()

	reason := c.Capabilities().Resolve(shape.op).Reason()
	if reason == "" {
		t.Fatal("the verdict refuses the shape without a reason")
	}

	_, err := compile(shape.op)
	if err == nil {
		t.Error("the verdict refuses the shape and the compiler builds it anyway")
	}

	if shape.partial && !errors.Is(err, driver.ErrUnsupported) {
		t.Errorf("a partial index compiled with %v, want an outright refusal", err)
	}

	if shape.keyed && !errors.Is(err, driver.ErrNeedsSession) {
		t.Errorf("an expression index compiled with %v, want a deferral to a session", err)
	}
}

func TestFunctionalIndexesWithStringLiteralsRoundTrip(t *testing.T) {
	eachServer(t, func(t *testing.T, s server, c *mysqlConn) {
		table := uniqueName(t) + "_sl"

		dropLater(t, c, table)
		drop(t.Context(), c, table)

		apply(t, c, ir.CreateTable{Table: table, Columns: []ir.Column{
			{Name: "id", Type: liveType(t, "int64")},
			{Name: "label", Type: liveType(t, "string(64)"), Nullable: true},
			{Name: "doc", Type: liveType(t, "json"), Nullable: true},
		}, PrimaryKey: []string{"id"}})

		for name, expression := range map[string]string{
			"a concatenated string literal": "concat(`label`, 'x')",
			"a quoted json path cast":       "cast(json_unquote(json_extract(`doc`, '$.k')) as char(32))",
		} {
			t.Run(name, func(t *testing.T) {
				op := ir.AddIndex{Table: table, Name: "ix_" + strings.Map(safeRune, name),
					Keys: []ir.IndexKey{{Expression: expression}}}

				if !c.Capabilities().Resolve(op).Allowed() {
					checkIndexShapeRefused(t, c, indexShapeCase{op: op, keyed: true})

					return
				}

				checkExpressionFixedPoint(t, c, table, op)
			})
		}
	})
}

// safeRune keeps a letter and turns anything else into an underscore, for a name out of a description.
func safeRune(r rune) rune {
	if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
		return r
	}

	return '_'
}

// checkExpressionFixedPoint builds an expression index, then drops and rebuilds it from the text the engine returned.
func checkExpressionFixedPoint(t *testing.T, c *mysqlConn, table string, op ir.AddIndex) {
	t.Helper()

	applyOps(t, c, ir.Operations{op})

	index := indexNamed(t, tableIn(t, introspect(t, c), table), op.Name)
	if index.Beyond != nil {
		t.Fatalf("the expression index is marked beyond %q", index.Beyond.Detail)
	}

	for _, key := range index.Keys {
		if strings.Contains(key.Expression, `\`) {
			t.Errorf("the expression read back still escaped: %q", key.Expression)
		}
	}

	drop := ir.DropIndex{Table: table, Name: op.Name, From: &ir.IndexDef{Keys: irKeys(index.Keys)}}
	applyOps(t, c, ir.Operations{drop})

	rebuilt, err := drop.Reverse()
	if err != nil {
		t.Fatalf("deriving the inverse of dropping the index: %v", err)
	}

	applyOps(t, c, ir.Operations{rebuilt})

	if again := indexNamed(t, tableIn(t, introspect(t, c), table), op.Name); !again.Equal(index) {
		t.Errorf("the rebuilt index read back as %+v, want %+v", again, index)
	}
}

// irKeys converts a snapshot's key parts into the operation's, which the differ does for real.
func irKeys(keys []schema.IndexKey) []ir.IndexKey {
	if len(keys) == 0 {
		return nil
	}

	out := make([]ir.IndexKey, len(keys))
	for at, key := range keys {
		out[at] = ir.IndexKey{Column: key.Column, Expression: key.Expression}
	}

	return out
}

// indexNamed returns one index of a table by name, failing the test when the table does not carry it.
func indexNamed(t *testing.T, table schema.Table, name string) schema.Index {
	t.Helper()

	for _, index := range table.Indexes {
		if index.Name == name {
			return index
		}
	}

	t.Fatalf("table %q carries no index %q: %+v", table.Name, name, table.Indexes)

	return schema.Index{}
}
