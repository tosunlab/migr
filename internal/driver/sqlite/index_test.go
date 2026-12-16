package sqlite

import (
	"testing"

	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

func TestScanCreateIndexReadsKeysAndPredicatePastQuotesAndParens(t *testing.T) {
	for _, one := range []struct {
		name  string
		sql   string
		keys  []string
		where string
	}{
		{
			name: "a quoted identifier holding a comma is one key, not two",
			sql:  `CREATE INDEX x ON t ("a,b", c)`,
			keys: []string{`"a,b"`, "c"},
		},
		{
			name: "a quoted identifier holding a paren does not open a nesting level",
			sql:  `CREATE INDEX x ON t ("a(b", c)`,
			keys: []string{`"a(b"`, "c"},
		},
		{
			name: "a bracketed identifier holding a comma is one key",
			sql:  `CREATE INDEX x ON t ([a,b], c)`,
			keys: []string{"[a,b]", "c"},
		},
		{
			name: "a backtick identifier holding a comma is one key",
			sql:  "CREATE INDEX x ON t (`a,b`, c)",
			keys: []string{"`a,b`", "c"},
		},
		{
			name: "a quoted table name holding a paren does not start the key list early",
			sql:  `CREATE INDEX x ON "weird(t" (c)`,
			keys: []string{"c"},
		},
		{
			name: "nested parentheses in a key expression stay one key",
			sql:  `CREATE INDEX x ON t (coalesce(a, b), c)`,
			keys: []string{"coalesce(a, b)", "c"},
		},
		{
			name:  "a string literal holding WHERE does not end the predicate early",
			sql:   `CREATE INDEX x ON t (c) WHERE v = 'a WHERE b'`,
			keys:  []string{"c"},
			where: `v = 'a WHERE b'`,
		},
		{
			name:  "a parenthesized predicate holding WHERE in a literal is read whole",
			sql:   `CREATE INDEX x ON t (a) WHERE (a > 0 AND b = 'WHERE')`,
			keys:  []string{"a"},
			where: `(a > 0 AND b = 'WHERE')`,
		},
		{
			name: "an index over every row carries no predicate",
			sql:  `CREATE UNIQUE INDEX x ON t ("a""b", lower(c))`,
			keys: []string{`"a""b"`, "lower(c)"},
		},
		{
			name: "a line comment trailing a key is stripped rather than attached",
			sql:  "CREATE INDEX x ON t (\n lower(email) -- case-insensitive lookup\n)",
			keys: []string{"lower(email)"},
		},
		{
			name: "a block comment after the key list is not a predicate",
			sql:  `CREATE INDEX x ON t (lower(email)) /* WHERE old */`,
			keys: []string{"lower(email)"},
		},
		{
			name: "a block comment before the key list does not become the key list",
			sql:  `CREATE INDEX i2 /* (email) */ ON users (lower(email))`,
			keys: []string{"lower(email)"},
		},
		{
			name:  "a line comment before WHERE does not start the predicate at its own WHERE",
			sql:   "CREATE INDEX x ON t (email) -- no WHERE here\n WHERE created_at IS NOT NULL",
			keys:  []string{"email"},
			where: "created_at IS NOT NULL",
		},
		{
			name:  "a comment sequence inside a string literal is preserved",
			sql:   `CREATE INDEX x ON t (email) WHERE note <> '-- not a /* comment */'`,
			keys:  []string{"email"},
			where: `note <> '-- not a /* comment */'`,
		},
	} {
		t.Run(one.name, func(t *testing.T) {
			keys, where, ok := scanCreateIndex(one.sql)
			if !ok {
				t.Fatalf("the scanner read no key list out of %q", one.sql)
			}

			if !equalStrings(keys, one.keys) {
				t.Errorf("keys read back as %q, want %q", keys, one.keys)
			}

			if where != one.where {
				t.Errorf("the predicate read back as %q, want %q", where, one.where)
			}
		})
	}
}

// equalStrings reports whether two string slices are the same list in the same order.
func equalStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}

	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}

	return true
}

func TestPartialAndExpressionIndexesRoundTripThroughIntrospection(t *testing.T) {
	for _, shape := range []struct {
		name string
		op   ir.AddIndex
	}{
		{"partial", ir.AddIndex{Table: "users", Name: "idx_live", Columns: []string{"email"},
			Where: "created_at IS NOT NULL"}},
		{"expression", ir.AddIndex{Table: "users", Name: "idx_lower",
			Keys: []ir.IndexKey{{Column: "id"}, {Expression: "lower(email)"}}}},
		{"unique partial", ir.AddIndex{Table: "users", Name: "uq_live", Columns: []string{"email"},
			Where: "created_at IS NOT NULL", Unique: true}},
		{"unique expression", ir.AddIndex{Table: "users", Name: "uq_lower",
			Keys: []ir.IndexKey{{Expression: "lower(email)"}}, Unique: true}},
	} {
		t.Run(shape.name, func(t *testing.T) {
			c := openMemory(t)
			apply(t, c, usersTable(t))
			apply(t, c, shape.op)

			built := indexNamed(t, c, shape.op.Name)
			checkShape(t, shape.op, built)

			apply(t, c, ir.DropIndex{Table: shape.op.Table, Name: shape.op.Name, From: recordedDef(built)})
			if _, held := indexHeld(t, c, shape.op.Name); held {
				t.Fatalf("the %s index survived its drop", shape.name)
			}

			undo, err := (ir.DropIndex{Table: shape.op.Table, Name: shape.op.Name, From: recordedDef(built)}).Reverse()
			if err != nil {
				t.Fatalf("reversing the drop of the %s index: %v", shape.name, err)
			}

			apply(t, c, undo)
			if rebuilt := indexNamed(t, c, shape.op.Name); !rebuilt.Equal(built) {
				t.Errorf("the %s index rebuilt from its recorded definition reads back as %+v, want %+v",
					shape.name, rebuilt, built)
			}
		})
	}
}

func TestCommentBearingIndexesRoundTripPastTheComments(t *testing.T) {
	for _, one := range []struct {
		name   string
		create string
		keys   []ir.IndexKey
		where  string
	}{
		{
			name:   "a line comment trailing an expression key",
			create: "CREATE INDEX \"ci\" ON \"tbl\" (\n lower(email) -- case-insensitive lookup\n)",
			keys:   []ir.IndexKey{{Expression: "lower(email)"}},
		},
		{
			name:   "a block comment after the key list of a non-partial index",
			create: `CREATE INDEX "ci" ON "tbl" (lower(email)) /* WHERE old */`,
			keys:   []ir.IndexKey{{Expression: "lower(email)"}},
		},
		{
			name:   "a line comment before a real WHERE",
			create: "CREATE INDEX \"ci\" ON \"tbl\" (email) -- no WHERE here\n WHERE created_at IS NOT NULL",
			where:  "created_at IS NOT NULL",
		},
		{
			name:   "a comment sequence kept inside a string literal",
			create: `CREATE INDEX "ci" ON "tbl" (email) WHERE note <> '-- not a /* comment */'`,
			where:  `note <> '-- not a /* comment */'`,
		},
	} {
		t.Run(one.name, func(t *testing.T) {
			c := openMemory(t)
			exec(t, c, `CREATE TABLE "tbl" ("id" integer PRIMARY KEY, "email" text, `+
				`"created_at" text, "note" text)`)
			exec(t, c, one.create)

			built := indexOf(t, c, "ci")
			if built.Beyond != nil {
				t.Fatalf("a comment-bearing index read back beyond the model: %v", built.Beyond)
			}

			if built.Where != one.where || !equalSchemaKeys(built.Keys, one.keys) {
				t.Fatalf("the index read back as keys %+v where %q, want keys %+v where %q",
					built.Keys, built.Where, one.keys, one.where)
			}

			apply(t, c, ir.DropIndex{Table: "tbl", Name: "ci", From: recordedDef(built)})

			undo, err := (ir.DropIndex{Table: "tbl", Name: "ci", From: recordedDef(built)}).Reverse()
			if err != nil {
				t.Fatalf("reversing the drop: %v", err)
			}

			apply(t, c, undo)
			if rebuilt := indexOf(t, c, "ci"); !rebuilt.Equal(built) {
				t.Errorf("the index rebuilt from its recorded definition reads back as %+v, want %+v",
					rebuilt, built)
			}
		})
	}
}

// indexOf reads the tbl table back and returns the index of the given name, failing when absent.
func indexOf(t *testing.T, c *sqliteConn, name string) schema.Index {
	t.Helper()

	for _, index := range tableIn(t, introspect(t, c), "tbl").Indexes {
		if index.Name == name {
			return index
		}
	}

	t.Fatalf("the tbl table holds no index %q", name)

	return schema.Index{}
}

// usersTable is the table every index shape in this test is built on.
func usersTable(t *testing.T) ir.CreateTable {
	t.Helper()

	return ir.CreateTable{Table: "users", Columns: []ir.Column{
		{Name: "id", Type: mustType(t, "uuid")},
		{Name: "email", Type: mustType(t, "string(255)")},
		{Name: "created_at", Type: mustType(t, "timestamptz"), Nullable: true},
	}, PrimaryKey: []string{"id"}}
}

// equalKeys compares schema keys against the ir keys a case expects, part by part.
func equalSchemaKeys(built []schema.IndexKey, want []ir.IndexKey) bool {
	if len(built) != len(want) {
		return false
	}

	for i := range built {
		if built[i].Column != want[i].Column || built[i].Expression != want[i].Expression {
			return false
		}
	}

	return true
}

// indexHeld reads the users table back and returns the index of the given name, and whether it holds one.
func indexHeld(t *testing.T, c *sqliteConn, name string) (schema.Index, bool) {
	t.Helper()

	for _, index := range tableIn(t, introspect(t, c), "users").Indexes {
		if index.Name == name {
			return index, true
		}
	}

	return schema.Index{}, false
}

// indexNamed reads the users table back and returns the index of the given name, failing when absent.
func indexNamed(t *testing.T, c *sqliteConn, name string) schema.Index {
	t.Helper()

	index, held := indexHeld(t, c, name)
	if !held {
		t.Fatalf("the users table holds no index %q", name)
	}

	return index
}

// checkShape asserts an index read back carrying the key, predicate, and uniqueness it was built with.
func checkShape(t *testing.T, op ir.AddIndex, built schema.Index) {
	t.Helper()

	if (op.Where != "") != (built.Where != "") || (len(op.Keys) > 0) != (len(built.Keys) > 0) ||
		op.Unique != built.Unique || built.Beyond != nil {
		t.Fatalf("the index built from %+v read back as %+v", op, built)
	}
}

// recordedDef records an introspected index as the definition a differ would carry in the drop of it.
func recordedDef(index schema.Index) *ir.IndexDef {
	def := &ir.IndexDef{Columns: index.Columns, Where: index.Where, Unique: index.Unique}
	for _, key := range index.Keys {
		def.Keys = append(def.Keys, ir.IndexKey{Column: key.Column, Expression: key.Expression})
	}

	return def
}
