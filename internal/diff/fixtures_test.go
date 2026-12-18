package diff

import (
	"slices"
	"testing"

	"github.com/tosunlab/migr/internal/schema"
)

// exact returns a column type a catalog answered precisely, which most of these fixtures carry.
func exact(t *testing.T, spelling string) schema.ColumnType {
	t.Helper()

	built, err := schema.ExactType(parse(t, spelling), spelling)
	if err != nil {
		t.Fatalf("ExactType(%q): %v", spelling, err)
	}

	return built
}

// ambiguous returns a column type whose native spelling names several logical types, best first.
func ambiguous(t *testing.T, spelling, native string) schema.ColumnType {
	t.Helper()

	built, err := schema.AmbiguousType(parse(t, spelling), native)
	if err != nil {
		t.Fatalf("AmbiguousType(%q, %q): %v", spelling, native, err)
	}

	return built
}

// opaque returns a column type naming no logical type at all, which is what a tsvector gets.
func opaque(t *testing.T, native string) schema.ColumnType {
	t.Helper()

	built, err := schema.UnknownType(native)
	if err != nil {
		t.Fatalf("UnknownType(%q): %v", native, err)
	}

	return built
}

// parse parses one of these fixtures' logical types, which are all written out in this package.
func parse(t *testing.T, spelling string) schema.Type {
	t.Helper()

	parsed, err := schema.Parse(spelling)
	if err != nil {
		t.Fatalf("Parse(%q): %v", spelling, err)
	}

	return parsed
}

// literal returns a default holding one value, which is what distinguishes empty from absent.
func literal(v string) *schema.ColumnDefault {
	return &schema.ColumnDefault{Literal: &v}
}

// marked returns the marker a driver puts on an element the operations cannot express.
func marked(detail string) *schema.Unrepresented {
	return &schema.Unrepresented{Detail: detail}
}

// empty is the schema of a namespace holding nothing, which an unmigrated database is.
func empty() schema.Snapshot {
	return schema.Snapshot{}
}

// users returns the one-table schema most of these cases change exactly one thing about.
func users(t *testing.T) schema.Snapshot {
	t.Helper()

	return schema.Snapshot{Tables: []schema.Table{usersTable(t)}}
}

// usersTable is the referenced table, keyed on a column every other fixture points at.
func usersTable(t *testing.T) schema.Table {
	t.Helper()

	return schema.Table{
		Name: "users",
		Columns: []schema.Column{
			{Name: "id", Type: exact(t, "int64")},
			{Name: "email", Type: exact(t, "string(255)")},
			{Name: "note", Type: exact(t, "text"), Nullable: true, Default: literal("")},
		},
		PrimaryKey: &schema.PrimaryKey{Name: "users_pkey", Columns: []string{"id"}},
	}
}

// ordersTable is the referencing table, carrying one of every constraint the operations can express.
func ordersTable(t *testing.T) schema.Table {
	t.Helper()

	return schema.Table{
		Name: "orders",
		Columns: []schema.Column{
			{Name: "id", Type: exact(t, "int64")},
			{Name: "code", Type: exact(t, "string(32)")},
			{Name: "total", Type: exact(t, "int32"), Nullable: true},
			{Name: "user_id", Type: exact(t, "int64"), Nullable: true},
		},
		PrimaryKey: &schema.PrimaryKey{Name: "orders_pkey", Columns: []string{"id"}},
		Indexes:    []schema.Index{{Name: "orders_total_idx", Columns: []string{"total"}}},
		Uniques:    []schema.Unique{{Name: "orders_code_key", Columns: []string{"code"}}},
		Checks:     []schema.Check{{Name: "orders_total_positive", Expression: "total > 0"}},
		ForeignKeys: []schema.ForeignKey{{
			Name: "orders_user_fk", Columns: []string{"user_id"},
			ReferencesTable: "users", ReferencesColumns: []string{"id"},
			OnDelete: schema.ActionCascade, OnUpdate: schema.ActionNoAction,
		}},
	}
}

// both returns the two-table schema, which is where every constraint operation comes from.
func both(t *testing.T) schema.Snapshot {
	t.Helper()

	return schema.Snapshot{Tables: []schema.Table{usersTable(t), ordersTable(t)}}
}

// withView returns a schema holding one view as well, whose body is engine text and compares as it.
func withView(t *testing.T, body string) schema.Snapshot {
	t.Helper()

	snapshot := users(t)
	snapshot.Views = []schema.View{{Name: "active_users", Query: body}}

	return snapshot
}

// changed returns one schema with one table rewritten, which is how these cases state a difference.
func changed(snapshot schema.Snapshot, name string, rewrite func(schema.Table) schema.Table) schema.Snapshot {
	rewritten := snapshot.Canonical()

	for i := range rewritten.Tables {
		if rewritten.Tables[i].Name == name {
			rewritten.Tables[i] = rewrite(rewritten.Tables[i])
		}
	}

	return rewritten
}

// withColumn returns a table carrying one more column than it did.
func withColumn(table schema.Table, column schema.Column) schema.Table {
	table.Columns = append(table.Columns, column)

	return table
}

// withoutColumn returns a table with one of its columns gone.
func withoutColumn(table schema.Table, name string) schema.Table {
	kept := make([]schema.Column, 0, len(table.Columns))

	for _, column := range table.Columns {
		if column.Name != name {
			kept = append(kept, column)
		}
	}

	table.Columns = kept

	return table
}

// rewriting returns a table with one of its columns replaced by what a rewrite makes of it.
func rewriting(table schema.Table, name string, rewrite func(schema.Column) schema.Column) schema.Table {
	rewritten := make([]schema.Column, 0, len(table.Columns))

	for _, column := range table.Columns {
		if column.Name == name {
			column = rewrite(column)
		}

		rewritten = append(rewritten, column)
	}

	table.Columns = rewritten

	return table
}

// tightened returns a column that no longer accepts null.
func tightened(column schema.Column) schema.Column {
	column.Nullable = false

	return column
}

// comparison is one pair of schemas these properties hold over, and what it is about.
type comparison struct {
	// name says what differs, which is what a failure names.
	name string
	// from is the schema being changed.
	from schema.Snapshot
	// to is the schema being changed into.
	to schema.Snapshot
	// confirmed is what an operator confirmed, which is empty for every case that is not a rename.
	confirmed Renames
}

// Together these emit every operation this differ emits at all, which is what coverage is derived
// from -- so a twenty-first operation fails that test until it is either emitted here or named in
// neverEmitted with the reason.

// commentedUsers is users with a comment on the table and on its note column, either left empty for none.
func commentedUsers(t *testing.T, table, note string) schema.Snapshot {
	t.Helper()

	return changed(users(t), "users", func(held schema.Table) schema.Table {
		held.Comment = table

		return rewriting(held, "note", func(column schema.Column) schema.Column {
			column.Comment = note

			return column
		})
	})
}

// shapedUsers is users with a partial unique index and an expression index, the shapes irVersion 4 added.
func shapedUsers(t *testing.T, predicate string) schema.Snapshot {
	t.Helper()

	return changed(users(t), "users", func(table schema.Table) schema.Table {
		table.Indexes = []schema.Index{
			{Name: "uq_users_live_email", Columns: []string{"email"}, Where: predicate, Unique: true},
			{Name: "idx_users_id_note", Keys: []schema.IndexKey{{Column: "id"}, {Expression: "lower(note)"}}},
			{Name: "idx_users_live_note", Columns: []string{"note"}, Where: "note <> ''"},
		}

		return table
	})
}

// computedUsers is users with a column the engine computes from email, kept as the caller says.
func computedUsers(t *testing.T, expression string, stored bool) schema.Snapshot {
	t.Helper()

	return changed(users(t), "users", func(table schema.Table) schema.Table {
		return withColumn(table, schema.Column{Name: "email_lower", Type: exact(t, "string(255)"),
			Nullable: true, Generated: &schema.Generated{Expression: expression, Stored: stored}})
	})
}

// numberedUsers is users with an invoice_numbers sequence beside it, counting as def says.
func numberedUsers(t *testing.T, def schema.SequenceDef) schema.Snapshot {
	t.Helper()

	held := users(t)
	held.Sequences = []schema.Sequence{{Name: "invoice_numbers", SequenceDef: def}}

	return held
}

// extendedUsers is users with the given extensions installed beside it.
func extendedUsers(t *testing.T, extensions ...schema.Extension) schema.Snapshot {
	t.Helper()

	held := users(t)
	held.Extensions = extensions

	return held
}

// archivedUsers is users with a table called archive, the name numberedArchive gives a sequence.
func archivedUsers(t *testing.T) schema.Snapshot {
	t.Helper()

	held := users(t)
	held.Tables = append(held.Tables, schema.Table{Name: "archive", Columns: []schema.Column{
		{Name: "id", Type: exact(t, "int64")}}})

	return held
}

// numberedArchive is users with a sequence called archive, the name archivedUsers gives a table.
func numberedArchive(t *testing.T) schema.Snapshot {
	t.Helper()

	held := users(t)
	held.Sequences = []schema.Sequence{{Name: "archive"}}

	return held
}

// comparisons are every pair the properties in this package are asserted over.
func comparisons(t *testing.T) []comparison {
	t.Helper()

	return []comparison{
		{"two tables arrive", empty(), both(t), Renames{}},
		{"two tables go", both(t), empty(), Renames{}},
		{"a column arrives and another goes",
			users(t),
			changed(users(t), "users", func(table schema.Table) schema.Table {
				return withColumn(withoutColumn(table, "note"),
					schema.Column{Name: "phone", Type: exact(t, "string(32)"), Nullable: true})
			}), Renames{}},
		{"a column is tightened",
			changed(users(t), "users", func(table schema.Table) schema.Table {
				return rewriting(table, "note", func(column schema.Column) schema.Column {
					column.Nullable = true

					return column
				})
			}),
			changed(users(t), "users", func(table schema.Table) schema.Table {
				return rewriting(table, "note", tightened)
			}), Renames{}},
		{"a column is retyped",
			users(t),
			changed(users(t), "users", func(table schema.Table) schema.Table {
				return rewriting(table, "email", func(column schema.Column) schema.Column {
					column.Type = exact(t, "text")

					return column
				})
			}), Renames{}},
		{"the key moves",
			users(t),
			changed(users(t), "users", func(table schema.Table) schema.Table {
				table.PrimaryKey = &schema.PrimaryKey{Columns: []string{"id", "email"}}

				return table
			}), Renames{}},
		{"comments arrive and change", commentedUsers(t, "people", "old memo"),
			commentedUsers(t, "everyone who signs in", "free text"), Renames{}},
		{"comments go", commentedUsers(t, "people", "old memo"), users(t), Renames{}},
		{"a sequence arrives", users(t), numberedUsers(t, schema.SequenceDef{
			Start: new(int64(1000)), Increment: new(int64(5)), Cache: new(int64(20))}), Renames{}},
		{"a sequence goes", numberedUsers(t, schema.SequenceDef{Cycle: true, Max: new(int64(99))}),
			users(t), Renames{}},
		{"a sequence counts differently", numberedUsers(t, schema.SequenceDef{}),
			numberedUsers(t, schema.SequenceDef{Increment: new(int64(-1))}), Renames{}},
		{"a table takes a dropped sequence's name", numberedArchive(t), archivedUsers(t), Renames{}},
		{"extensions arrive", users(t), extendedUsers(t, schema.Extension{Name: "earthdistance"},
			schema.Extension{Name: "cube", ExtensionDef: schema.ExtensionDef{Version: new("1.4")}}),
			Renames{}},
		{"extensions go", extendedUsers(t, schema.Extension{Name: "cube"},
			schema.Extension{Name: "earthdistance"}), users(t), Renames{}},
		{"extensions arrive with the tables", empty(), extendedUsers(t,
			schema.Extension{Name: "pgcrypto"}), Renames{}},
		{"a sequence takes a dropped table's name", archivedUsers(t), numberedArchive(t), Renames{}},
		{"a generated column arrives", users(t), computedUsers(t, "lower(email)", true), Renames{}},
		{"a generated column goes", computedUsers(t, "lower(email)", false), users(t), Renames{}},
		{"a table arrives computing a column", empty(), computedUsers(t, "lower(email)", true), Renames{}},
		{"shaped indexes arrive", users(t), shapedUsers(t, "note IS NOT NULL"), Renames{}},
		{"shaped indexes go", shapedUsers(t, "note IS NOT NULL"), users(t), Renames{}},
		{"a predicate changes", shapedUsers(t, "note IS NOT NULL"), shapedUsers(t, "id > 0"), Renames{}},
		{"a table arrives with shaped indexes", empty(), shapedUsers(t, "id > 0"), Renames{}},
		{"a commented table arrives", empty(), commentedUsers(t, "people", "free text"), Renames{}},
		{"a comment on a column renamed with it", commentedUsers(t, "", "old memo"),
			changed(commentedUsers(t, "", "the memo"), "users", func(table schema.Table) schema.Table {
				return rewriting(table, "note", func(column schema.Column) schema.Column {
					column.Name = "memo"

					return column
				})
			}),
			Renames{Columns: []ColumnRename{{Table: "users", From: "note", To: "memo"}}}},
		{"a key column renamed under an expression index", shapedUsers(t, "note IS NOT NULL"),
			changed(shapedUsers(t, "note IS NOT NULL"), "users", func(table schema.Table) schema.Table {
				rekeyed(table.Indexes, "idx_users_id_note", 0, schema.IndexKey{Column: "key"})

				return rewriting(table, "id", func(column schema.Column) schema.Column {
					column.Name = "key"

					return column
				})
			}),
			Renames{Columns: []ColumnRename{{Table: "users", From: "id", To: "key"}}}},
		{"a column the predicate and expression spell, renamed", shapedUsers(t, "note IS NOT NULL"),
			changed(shapedUsers(t, "memo IS NOT NULL"), "users", func(table schema.Table) schema.Table {
				rekeyed(table.Indexes, "idx_users_id_note", 1, schema.IndexKey{Expression: "lower(memo)"})
				for i := range table.Indexes {
					if table.Indexes[i].Name == "idx_users_live_note" {
						table.Indexes[i] = schema.Index{Name: "idx_users_live_note", Columns: []string{"memo"},
							Where: "memo <> ''"}
					}
				}

				return rewriting(table, "note", func(column schema.Column) schema.Column {
					column.Name = "memo"

					return column
				})
			}),
			Renames{Columns: []ColumnRename{{Table: "users", From: "note", To: "memo"}}}},
		{"a view arrives", users(t), withView(t, "SELECT id FROM users"), Renames{}},
		{"a view goes", withView(t, "SELECT id FROM users"), users(t), Renames{}},
		{"a view's body moves",
			withView(t, "SELECT id FROM users"),
			withView(t, "SELECT id, email FROM users"), Renames{}},
		{"a confirmed table rename", both(t), tableRenamedTo(t, "clients"),
			Renames{Tables: []TableRename{{From: "users", To: "clients"}}}},
		{"a confirmed column rename", both(t), columnRenamedTo(t, "memo"),
			Renames{Columns: []ColumnRename{{Table: "users", From: "note", To: "memo"}}}},
		{"a confirmed rename of both at once", both(t), bothRenamed(t),
			Renames{
				Tables:  []TableRename{{From: "users", To: "clients"}},
				Columns: []ColumnRename{{Table: "clients", From: "note", To: "memo"}},
			}},
		{"a rename alongside a change the same table needs", both(t),
			changed(columnRenamedTo(t, "memo"), "orders", func(table schema.Table) schema.Table {
				return withColumn(table, schema.Column{Name: "ref", Type: exact(t, "string(8)"),
					Nullable: true})
			}),
			Renames{Columns: []ColumnRename{{Table: "users", From: "note", To: "memo"}}}},
	}
}

// Every rename fixture is also a comparison, so the properties over the whole list -- that every
// operation validates, that the list inverts, that the engine's own gate permits it, that it is
// deterministic -- all cover a confirmed rename without any of them naming one.

// staffed is one table whose foreign key references its own key, the column a rename moves.
func staffed(t *testing.T, key string) schema.Snapshot {
	t.Helper()

	return schema.Snapshot{Tables: []schema.Table{{
		Name: "employees",
		Columns: []schema.Column{
			{Name: key, Type: exact(t, "int64")},
			{Name: "manager_id", Type: exact(t, "int64"), Nullable: true},
		},
		PrimaryKey: &schema.PrimaryKey{Name: "employees_pkey", Columns: []string{key}},
		ForeignKeys: []schema.ForeignKey{{
			Name: "employees_manager_fk", Columns: []string{"manager_id"},
			ReferencesTable: "employees", ReferencesColumns: []string{key},
			OnDelete: schema.ActionSetNull, OnUpdate: schema.ActionNoAction,
		}},
	}}}
}

// tableRenamedTo is the two-table schema with the referenced table under another name.
func tableRenamedTo(t *testing.T, name string) schema.Snapshot {
	t.Helper()

	renamed := both(t)

	for i := range renamed.Tables {
		if renamed.Tables[i].Name == "users" {
			renamed.Tables[i].Name = name
			renamed.Tables[i].PrimaryKey = &schema.PrimaryKey{Name: name + "_pkey",
				Columns: []string{"id"}}
		}

		for j := range renamed.Tables[i].ForeignKeys {
			if renamed.Tables[i].ForeignKeys[j].ReferencesTable == "users" {
				renamed.Tables[i].ForeignKeys[j].ReferencesTable = name
			}
		}
	}

	return renamed.Canonical()
}

// columnRenamedTo is the two-table schema with the referenced table's nullable column renamed.
func columnRenamedTo(t *testing.T, name string) schema.Snapshot {
	t.Helper()

	return changed(both(t), "users", func(table schema.Table) schema.Table {
		return renamedColumnTo(table, "note", name)
	})
}

// bothRenamed is the two-table schema with the referenced table and one of its columns renamed.
func bothRenamed(t *testing.T) schema.Snapshot {
	t.Helper()

	return changed(tableRenamedTo(t, "clients"), "clients", func(table schema.Table) schema.Table {
		return renamedColumnTo(table, "note", "memo")
	})
}

// renamedColumnTo returns a table with one of its columns under another name.
func renamedColumnTo(table schema.Table, from, to string) schema.Table {
	return rewriting(table, from, func(column schema.Column) schema.Column {
		column.Name = to

		return column
	})
}

// rekeyed replaces one key part of the named index, the indexes being held in whatever order canonical put them.
func rekeyed(indexes []schema.Index, name string, at int, part schema.IndexKey) {
	for i := range indexes {
		if indexes[i].Name == name {
			indexes[i].Keys = slices.Clone(indexes[i].Keys)
			indexes[i].Keys[at] = part
		}
	}
}
