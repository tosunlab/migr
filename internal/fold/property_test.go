package fold_test

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/tosunlab/migr/internal/diff"
	"github.com/tosunlab/migr/internal/fold"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// The curated comparisons say the differ and the projection are inverses over pairs somebody thought
// of. This says it over pairs nobody did: a seed builds a schema, a run of random changes turns a copy
// of it into a second one, and the renames among those changes are what an operator confirmed. Table
// and column renames, self and cross foreign keys, keys, indexes, uniques, checks and views all move
// at once -- which is how a throwaway version of this found the self-referencing rename bug in three
// seconds. Every pair is a pure function of its seed, so a failure names the seed that replays it.

// propertySeeds is how many generated pairs make test holds the round trip over.
const propertySeeds = 5000

// spellings are the column types a generated column is drawn from.
var spellings = []string{"int64", "int32", "string(64)", "text", "bool", "uuid", "decimal(10,2)", "timestamptz"}

func TestEveryGeneratedPairRoundTripsThroughDiffAndFold(t *testing.T) {
	for seed := range uint64(propertySeeds) {
		holdsRoundTrip(t, seed)

		if t.Failed() {
			t.Fatalf("seed %d broke the round trip; f.Add(uint64(%d)) in FuzzDiffAndFoldRoundTrip keeps it "+
				"as a regression case", seed, seed)
		}
	}
}

func FuzzDiffAndFoldRoundTrip(f *testing.F) {
	for seed := range uint64(16) {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, seed uint64) {
		holdsRoundTrip(t, seed)
	})
}

// holdsRoundTrip checks the three properties over the pair one seed generates, describing the pair where one fails.
func holdsRoundTrip(t *testing.T, seed uint64) {
	t.Helper()

	from, to, confirmed := generated(t, seed)

	ops, refused := diff.Diff(from, to, confirmed)
	for _, problem := range refused {
		t.Errorf("seed %d: the differ refused part of a pair it can express: %s", seed, problem.Describe())
	}

	if !t.Failed() {
		reaches(t, seed, "Forward(a, Diff(a, b))", from, ops, to)
		reachesBack(t, seed, from, to, ops)
	}

	if t.Failed() {
		t.Logf("seed %d\n\na:\n%s\n\nb:\n%s\n\nrenames: %+v\n\nproposed:\n%s", seed, render(t, from),
			render(t, to), confirmed, marshaled(t, ops))
	}
}

// reachesBack checks that the derived down folds the target back onto the source.
func reachesBack(t *testing.T, seed uint64, from, to schema.Snapshot, ops ir.Operations) {
	t.Helper()

	undo, err := ir.ReverseAll(ops)
	if err != nil {
		t.Errorf("seed %d: deriving the down of what the differ proposed: %v", seed, err)

		return
	}

	reaches(t, seed, "Forward(b, ReverseAll(Diff(a, b)))", to, undo, from)
}

// reaches folds a list onto a schema one operation at a time, holding every step to a table with columns and the end to want.
func reaches(t *testing.T, seed uint64, what string, start schema.Snapshot, ops ir.Operations, want schema.Snapshot) {
	t.Helper()

	state := start

	for i := range ops {
		var unfoldable []fold.Refusal

		state, unfoldable = fold.Forward(state, ops[i:i+1])
		for _, problem := range unfoldable {
			t.Errorf("seed %d: %s could not fold operation %d: %s", seed, what, i+1, problem.Describe())
		}

		if table, ok := columnless(state); ok {
			t.Errorf("seed %d: %s leaves table %q with no columns after operation %d (%s)", seed, what,
				table, i+1, ops[i].Kind())
		}
	}

	canonical := want.Canonical()
	if reduced := fold.Comparable(canonical, state); !reduced.Equal(canonical) {
		t.Errorf("seed %d: %s did not reach its target\n\nwant:\n%s\n\ngot:\n%s", seed, what,
			render(t, canonical), render(t, reduced))
	}
}

// columnless names a table the schema holds without a column, which no engine can hold.
func columnless(held schema.Snapshot) (string, bool) {
	for _, table := range held.Tables {
		if len(table.Columns) == 0 {
			return table.Name, true
		}
	}

	return "", false
}

// marshaled renders an operation list for a failure.
func marshaled(t *testing.T, ops ir.Operations) string {
	t.Helper()

	data, err := ir.Marshal(ops)
	if err != nil {
		t.Fatalf("rendering the proposed operations: %v", err)
	}

	return string(data)
}

// generated builds the pair one seed names: a schema, a second one a run of random changes made of it, and the renames among those changes.
func generated(t *testing.T, seed uint64) (schema.Snapshot, schema.Snapshot, diff.Renames) {
	t.Helper()

	w := &world{rng: rand.New(rand.NewPCG(seed, 0)), types: columnTypes(t)}

	for range 1 + w.rng.IntN(4) {
		w.addTable()
	}

	for range w.rng.IntN(3) {
		w.addView()
	}

	w.settle()
	from := w.snapshot()

	for range w.rng.IntN(7) {
		mutations[w.rng.IntN(len(mutations))](w)
	}

	return from, w.snapshot(), w.renames()
}

// columnTypes builds every spelling a generated column may carry.
func columnTypes(t *testing.T) []schema.ColumnType {
	t.Helper()

	types := make([]schema.ColumnType, 0, len(spellings))
	for _, spelling := range spellings {
		types = append(types, exact(t, spelling))
	}

	return types
}

// mutations are the changes one step of turning the first schema into the second may make, renames twice as likely.
var mutations = []func(*world){
	(*world).renameTable, (*world).renameTable, (*world).renameColumn, (*world).renameColumn,
	(*world).addColumn, (*world).dropColumn, (*world).replaceColumns, (*world).alterColumn,
	(*world).addTable, (*world).dropTable, (*world).addIndex, (*world).dropIndex,
	(*world).addUnique, (*world).dropUnique, (*world).addCheck, (*world).dropCheck,
	(*world).addForeignKey, (*world).dropForeignKey, (*world).addPrimaryKey, (*world).dropPrimaryKey,
	(*world).addView, (*world).dropView, (*world).changeView,
}

// world is a schema being generated or changed, remembering what each table and column was called in the first schema.
type world struct {
	rng     *rand.Rand
	types   []schema.ColumnType
	tables  []*entity
	views   []schema.View
	counter int
}

// entity is one table of a world, with the names it and its columns had in the first schema.
type entity struct {
	table schema.Table
	// origin is the table's name in the first schema, empty where a change added it.
	origin string
	// columns maps each column's name now to its name in the first schema, empty where a change added it.
	columns map[string]string
}

// name returns a name nothing in the world has held, so no change can collide with another.
func (w *world) name(prefix string) string {
	w.counter++

	return fmt.Sprintf("%s%d", prefix, w.counter)
}

// settle records the world as the first schema, which is what every later rename is measured against.
func (w *world) settle() {
	for _, e := range w.tables {
		e.origin = e.table.Name

		for _, column := range e.table.Columns {
			e.columns[column.Name] = column.Name
		}
	}
}

// snapshot returns the world as a schema sharing no memory with it, so later changes leave it alone.
func (w *world) snapshot() schema.Snapshot {
	held := schema.Snapshot{Views: slices.Clone(w.views)}
	for _, e := range w.tables {
		held.Tables = append(held.Tables, cloneTable(e.table))
	}

	return held
}

// renames returns every table and column of the first schema that is still here under another name.
func (w *world) renames() diff.Renames {
	var confirmed diff.Renames

	for _, e := range w.tables {
		if e.origin != "" && e.origin != e.table.Name {
			confirmed.Tables = append(confirmed.Tables, diff.TableRename{From: e.origin, To: e.table.Name})
		}

		for _, column := range e.table.Columns {
			if was := e.columns[column.Name]; was != "" && was != column.Name {
				confirmed.Columns = append(confirmed.Columns,
					diff.ColumnRename{Table: e.table.Name, From: was, To: column.Name})
			}
		}
	}

	return confirmed
}

// cloneTable copies a table down to every slice it holds.
func cloneTable(table schema.Table) schema.Table {
	table.Columns = slices.Clone(table.Columns)

	if table.PrimaryKey != nil {
		key := *table.PrimaryKey
		key.Columns = slices.Clone(key.Columns)
		table.PrimaryKey = &key
	}

	table.Indexes = slices.Clone(table.Indexes)
	for i := range table.Indexes {
		table.Indexes[i].Columns = slices.Clone(table.Indexes[i].Columns)
	}

	table.Uniques = slices.Clone(table.Uniques)
	for i := range table.Uniques {
		table.Uniques[i].Columns = slices.Clone(table.Uniques[i].Columns)
	}

	table.Checks = slices.Clone(table.Checks)

	table.ForeignKeys = slices.Clone(table.ForeignKeys)
	for i := range table.ForeignKeys {
		table.ForeignKeys[i].Columns = slices.Clone(table.ForeignKeys[i].Columns)
		table.ForeignKeys[i].ReferencesColumns = slices.Clone(table.ForeignKeys[i].ReferencesColumns)
	}

	return table
}

// someTable picks a table, reporting false where the world holds none.
func (w *world) someTable(keep func(*entity) bool) (*entity, bool) {
	candidates := slices.DeleteFunc(slices.Clone(w.tables), func(e *entity) bool { return !keep(e) })
	if len(candidates) == 0 {
		return nil, false
	}

	return candidates[w.rng.IntN(len(candidates))], true
}

// anyTable keeps every table.
func anyTable(*entity) bool { return true }

// someColumns picks one or two distinct columns of a table.
func (w *world) someColumns(e *entity) []string {
	n := 1 + w.rng.IntN(min(2, len(e.table.Columns)))

	picked := make([]string, 0, n)
	for _, i := range w.rng.Perm(len(e.table.Columns))[:n] {
		picked = append(picked, e.table.Columns[i].Name)
	}

	return picked
}

// appendColumn adds a column of the given type to a table and returns its name.
func (w *world) appendColumn(e *entity, of schema.ColumnType, nullable bool) string {
	name := w.name("c")
	e.table.Columns = append(e.table.Columns, schema.Column{Name: name, Type: of, Nullable: nullable})
	e.columns[name] = ""

	return name
}

// anyType picks a column type.
func (w *world) anyType() schema.ColumnType {
	return w.types[w.rng.IntN(len(w.types))]
}

// addTable adds a table of one to four columns, with whatever keys, indexes and checks chance gives it.
func (w *world) addTable() {
	e := &entity{columns: map[string]string{}}
	e.table.Name = w.name("t")

	for range 1 + w.rng.IntN(4) {
		w.appendColumn(e, w.anyType(), w.rng.IntN(2) == 0)
	}

	w.tables = append(w.tables, e)

	if w.rng.IntN(2) == 0 {
		w.keyTable(e)
	}

	for range w.rng.IntN(3) {
		w.indexTable(e)
	}

	if w.rng.IntN(3) == 0 {
		w.uniqueTable(e)
	}

	if w.rng.IntN(3) == 0 {
		w.checkTable(e)
	}

	if w.rng.IntN(2) == 0 {
		w.keyFrom(e)
	}
}

// keyTable gives a table without a primary key one over a column it makes NOT NULL.
func (w *world) keyTable(e *entity) {
	if e.table.PrimaryKey != nil {
		return
	}

	column := &e.table.Columns[w.rng.IntN(len(e.table.Columns))]
	column.Nullable = false
	e.table.PrimaryKey = &schema.PrimaryKey{Name: w.name("pk"), Columns: []string{column.Name}}
}

// indexTable adds an index over one or two of a table's columns; a unique one is a unique constraint, as every driver reports it.
func (w *world) indexTable(e *entity) {
	e.table.Indexes = append(e.table.Indexes, schema.Index{Name: w.name("ix"), Columns: w.someColumns(e)})
}

// uniqueTable adds a unique constraint over one or two of a table's columns.
func (w *world) uniqueTable(e *entity) {
	e.table.Uniques = append(e.table.Uniques, schema.Unique{Name: w.name("uq"), Columns: w.someColumns(e)})
}

// checkTable adds a check whose expression names no column, so a column rename leaves it true.
func (w *world) checkTable(e *entity) {
	name := w.name("ck")
	e.table.Checks = append(e.table.Checks, schema.Check{Name: name, Expression: fmt.Sprintf("%d > 0", w.counter)})
}

// keyFrom adds a column to a table and a foreign key from it to a single-column primary key, its own table's included.
func (w *world) keyFrom(e *entity) {
	referenced, ok := w.someTable(func(r *entity) bool {
		return r.table.PrimaryKey != nil && len(r.table.PrimaryKey.Columns) == 1
	})
	if !ok {
		return
	}

	target := referenced.table.PrimaryKey.Columns[0]
	column, _ := referenced.table.Column(target)
	name := w.appendColumn(e, column.Type, true)

	e.table.ForeignKeys = append(e.table.ForeignKeys, schema.ForeignKey{Name: w.name("fk"),
		Columns: []string{name}, ReferencesTable: referenced.table.Name, ReferencesColumns: []string{target}})
}

// renameTable renames a table of the first schema not yet renamed, and every foreign key pointing at it.
func (w *world) renameTable() {
	e, ok := w.someTable(func(e *entity) bool { return e.origin != "" && e.origin == e.table.Name })
	if !ok {
		return
	}

	was, now := e.table.Name, w.name("t")

	for _, other := range w.tables {
		for i := range other.table.ForeignKeys {
			if other.table.ForeignKeys[i].ReferencesTable == was {
				other.table.ForeignKeys[i].ReferencesTable = now
			}
		}
	}

	e.table.Name = now
}

// renameColumn renames a column of the first schema not yet renamed, everywhere it is named.
func (w *world) renameColumn() {
	e, ok := w.someTable(func(e *entity) bool { return e.origin != "" })
	if !ok {
		return
	}

	var original []string

	for _, column := range e.table.Columns {
		if e.columns[column.Name] == column.Name {
			original = append(original, column.Name)
		}
	}

	if len(original) == 0 {
		return
	}

	was, now := original[w.rng.IntN(len(original))], w.name("c")
	w.renameIn(e, was, now)
}

// renameIn renames one column of a table in the table, its constraints, and every foreign key pointing at it.
func (w *world) renameIn(e *entity, was, now string) {
	for i := range e.table.Columns {
		if e.table.Columns[i].Name == was {
			e.table.Columns[i].Name = now
		}
	}

	if e.table.PrimaryKey != nil {
		replace(e.table.PrimaryKey.Columns, was, now)
	}

	for i := range e.table.Indexes {
		replace(e.table.Indexes[i].Columns, was, now)
	}

	for i := range e.table.Uniques {
		replace(e.table.Uniques[i].Columns, was, now)
	}

	for i := range e.table.ForeignKeys {
		replace(e.table.ForeignKeys[i].Columns, was, now)
	}

	for _, other := range w.tables {
		for i := range other.table.ForeignKeys {
			if other.table.ForeignKeys[i].ReferencesTable == e.table.Name {
				replace(other.table.ForeignKeys[i].ReferencesColumns, was, now)
			}
		}
	}

	e.columns[now] = e.columns[was]
	delete(e.columns, was)
}

// replace renames one name in a list of them, in place.
func replace(names []string, was, now string) {
	for i := range names {
		if names[i] == was {
			names[i] = now
		}
	}
}

// addColumn adds a column to a table.
func (w *world) addColumn() {
	if e, ok := w.someTable(anyTable); ok {
		w.appendColumn(e, w.anyType(), w.rng.IntN(2) == 0)
	}
}

// dropColumn drops a column and everything over it, adding another first where it is the table's last.
func (w *world) dropColumn() {
	e, ok := w.someTable(anyTable)
	if !ok {
		return
	}

	dropped := e.table.Columns[w.rng.IntN(len(e.table.Columns))].Name

	if len(e.table.Columns) == 1 {
		w.appendColumn(e, w.anyType(), true)
	}

	w.removeColumn(e, dropped)
}

// replaceColumns swaps every column a table has for new ones, the shape that most tempts a table into holding none.
func (w *world) replaceColumns() {
	e, ok := w.someTable(anyTable)
	if !ok {
		return
	}

	old := make([]string, 0, len(e.table.Columns))
	for _, column := range e.table.Columns {
		old = append(old, column.Name)
	}

	for range 1 + w.rng.IntN(2) {
		w.appendColumn(e, w.anyType(), w.rng.IntN(2) == 0)
	}

	for _, name := range old {
		w.removeColumn(e, name)
	}
}

// removeColumn removes a column from a table with every constraint over it and every foreign key pointing at it.
func (w *world) removeColumn(e *entity, name string) {
	named := func(names []string) bool { return slices.Contains(names, name) }

	e.table.Columns = slices.DeleteFunc(e.table.Columns, func(c schema.Column) bool { return c.Name == name })
	delete(e.columns, name)

	if e.table.PrimaryKey != nil && named(e.table.PrimaryKey.Columns) {
		w.removePrimaryKey(e)
	}

	e.table.Indexes = slices.DeleteFunc(e.table.Indexes, func(i schema.Index) bool { return named(i.Columns) })
	e.table.Uniques = slices.DeleteFunc(e.table.Uniques, func(u schema.Unique) bool { return named(u.Columns) })
	e.table.ForeignKeys = slices.DeleteFunc(e.table.ForeignKeys,
		func(k schema.ForeignKey) bool { return named(k.Columns) })
}

// removePrimaryKey drops a table's primary key and every foreign key pointing at the table, which all point at it.
func (w *world) removePrimaryKey(e *entity) {
	e.table.PrimaryKey = nil
	w.dropKeysTo(e.table.Name)
}

// dropKeysTo removes every foreign key pointing at a table.
func (w *world) dropKeysTo(table string) {
	for _, other := range w.tables {
		other.table.ForeignKeys = slices.DeleteFunc(other.table.ForeignKeys,
			func(k schema.ForeignKey) bool { return k.ReferencesTable == table })
	}
}

// alterColumn retypes a column or flips its nullability, where no key holds it.
func (w *world) alterColumn() {
	e, ok := w.someTable(anyTable)
	if !ok {
		return
	}

	keyed := func(name string) bool {
		if e.table.PrimaryKey != nil && slices.Contains(e.table.PrimaryKey.Columns, name) {
			return true
		}

		return slices.ContainsFunc(e.table.ForeignKeys,
			func(k schema.ForeignKey) bool { return slices.Contains(k.Columns, name) })
	}

	i := w.rng.IntN(len(e.table.Columns))
	if keyed(e.table.Columns[i].Name) {
		return
	}

	if w.rng.IntN(2) == 0 {
		e.table.Columns[i].Nullable = !e.table.Columns[i].Nullable

		return
	}

	e.table.Columns[i].Type = w.anyType()
}

// dropTable drops a table and every foreign key pointing at it.
func (w *world) dropTable() {
	e, ok := w.someTable(anyTable)
	if !ok {
		return
	}

	w.tables = slices.DeleteFunc(w.tables, func(other *entity) bool { return other == e })
	w.dropKeysTo(e.table.Name)
}

// addIndex adds an index to a table.
func (w *world) addIndex() {
	if e, ok := w.someTable(anyTable); ok {
		w.indexTable(e)
	}
}

// dropIndex drops one of a table's indexes.
func (w *world) dropIndex() {
	if e, ok := w.someTable(func(e *entity) bool { return len(e.table.Indexes) > 0 }); ok {
		i := w.rng.IntN(len(e.table.Indexes))
		e.table.Indexes = slices.Delete(e.table.Indexes, i, i+1)
	}
}

// addUnique adds a unique constraint to a table.
func (w *world) addUnique() {
	if e, ok := w.someTable(anyTable); ok {
		w.uniqueTable(e)
	}
}

// dropUnique drops one of a table's unique constraints.
func (w *world) dropUnique() {
	if e, ok := w.someTable(func(e *entity) bool { return len(e.table.Uniques) > 0 }); ok {
		i := w.rng.IntN(len(e.table.Uniques))
		e.table.Uniques = slices.Delete(e.table.Uniques, i, i+1)
	}
}

// addCheck adds a check to a table.
func (w *world) addCheck() {
	if e, ok := w.someTable(anyTable); ok {
		w.checkTable(e)
	}
}

// dropCheck drops one of a table's checks.
func (w *world) dropCheck() {
	if e, ok := w.someTable(func(e *entity) bool { return len(e.table.Checks) > 0 }); ok {
		i := w.rng.IntN(len(e.table.Checks))
		e.table.Checks = slices.Delete(e.table.Checks, i, i+1)
	}
}

// addForeignKey adds a foreign key from a table to a primary key, its own included.
func (w *world) addForeignKey() {
	if e, ok := w.someTable(anyTable); ok {
		w.keyFrom(e)
	}
}

// dropForeignKey drops one of a table's foreign keys.
func (w *world) dropForeignKey() {
	if e, ok := w.someTable(func(e *entity) bool { return len(e.table.ForeignKeys) > 0 }); ok {
		i := w.rng.IntN(len(e.table.ForeignKeys))
		e.table.ForeignKeys = slices.Delete(e.table.ForeignKeys, i, i+1)
	}
}

// addPrimaryKey keys a table that has no primary key.
func (w *world) addPrimaryKey() {
	if e, ok := w.someTable(func(e *entity) bool { return e.table.PrimaryKey == nil }); ok {
		w.keyTable(e)
	}
}

// dropPrimaryKey drops a table's primary key and every foreign key pointing at it.
func (w *world) dropPrimaryKey() {
	if e, ok := w.someTable(func(e *entity) bool { return e.table.PrimaryKey != nil }); ok {
		w.removePrimaryKey(e)
	}
}

// addView adds a view whose body names no table, so a table rename leaves it true.
func (w *world) addView() {
	name := w.name("v")
	w.views = append(w.views, schema.View{Name: name, Query: fmt.Sprintf("SELECT %d AS one", w.counter)})
}

// dropView drops a view.
func (w *world) dropView() {
	if len(w.views) > 0 {
		i := w.rng.IntN(len(w.views))
		w.views = slices.Delete(w.views, i, i+1)
	}
}

// changeView gives a view another body.
func (w *world) changeView() {
	if len(w.views) > 0 {
		w.views[w.rng.IntN(len(w.views))].Query = fmt.Sprintf("SELECT %s AS one", w.name(""))
	}
}
