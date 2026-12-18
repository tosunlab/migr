package diff

import (
	"slices"

	"github.com/tosunlab/migr/internal/ir"
)

// One fixed order rather than a topological sort, because no operation carries a foreign key inline:
// ir.CreateTable holds columns and a primary key and nothing else, so every real dependency between
// two operations is a boundary between two kinds. Within a kind the order is the walk's, which is
// canonical.
//
// Drops come before creates because an index name is namespace-scoped on PostgreSQL, so a name moving
// from one table to another must be freed before it is claimed.
//
// The seventeen that are not renames are exactly their own mirror: every pair sits at opposite ends
// and alter_column, which inverts to itself, sits in the middle. So reversing a list of them gives a
// list in this order, which is what makes a derived down of a generated migration runnable rather
// than merely well formed. A test holds every one of the seventeen to its mirror, so a kind moved out
// of place fails rather than quietly costing that.
//
// A check is dropped before a foreign key and added after one, which is the one place that mirror
// moved: MySQL 8.0 refuses to rename a column a check constraint names (error 3959, measured --
// MariaDB 11.4 allows it and every other constraint kind allows it on every server), so the check
// has to be gone before the rename below it. The two ends swap together, so the mirror survives.
//
// A column is added before one is dropped, the other place the mirror moved: SQLite, MySQL and
// MariaDB refuse to drop a table's last column (PostgreSQL alone allows a table of none), so
// replacing a table's only column has to add the new one first. Every constraint over a dropped
// column is already gone above it and every one over an added column comes after it, so nothing
// else depends on the swap. The two ends swap together, so the mirror survives.

// An index whose key or predicate is engine text is placed where a check is, and for the check's
// reason: its text names columns as they were, and an engine rewrites it on a rename (PostgreSQL,
// SQLite) or refuses the rename while it stands (MySQL). So it is dropped above rename_column,
// recording its column parts under their old names, and added after the foreign keys -- which is
// safe because no engine lets an index with an expression or a predicate back a foreign key, the
// reason drop_index otherwise waits below drop_foreign_key. These two are slots rather than kinds.
const (
	// slotDropIndexText is a drop_index whose recorded key or predicate is engine text.
	slotDropIndexText ir.Kind = "drop_index (engine text)"
	// slotAddIndexText is an add_index whose key or predicate is engine text.
	slotAddIndexText ir.Kind = "add_index (engine text)"
)

// textualIndex reports an index definition whose key or predicate is engine text rather than column names.
func textualIndex(def ir.IndexDef) bool {
	return len(def.Keys) > 0 || def.Where != ""
}

// slotOf names where in the order one operation goes: its kind, or the engine-text index slot.
func slotOf(op ir.Operation) ir.Kind {
	switch o := op.(type) {
	case ir.AddIndex:
		if textualIndex(o.Def()) {
			return slotAddIndexText
		}
	case ir.DropIndex:
		if o.From != nil && textualIndex(*o.From) {
			return slotDropIndexText
		}
	}

	return op.Kind()
}

// A stand-alone sequence shares the namespace tables and views live in, so drop_sequence opens the
// core and create_sequence closes it: a name a dropped sequence held is free before any table or
// view claims it, and a name a dropped or renamed table or view held is free before a sequence does.
// The two sit at opposite ends, so the mirror survives.

// An extension installs what tables may use -- a type, a function a default calls, an operator class
// an index names -- so create_extension opens the core before anything that could use it, and
// drop_extension closes it after everything that stopped using it is gone. It names no table, view
// or column, so it can precede the renames.

// core is every operation this differ emits that is not a rename, in the order it emits them.
var core = []ir.Kind{
	ir.KindCreateExtension,
	ir.KindDropSequence,
	ir.KindDropView,
	ir.KindDropCheck,
	slotDropIndexText,
	ir.KindDropForeignKey,
	ir.KindDropIndex,
	ir.KindDropUnique,
	ir.KindDropPrimaryKey,
	ir.KindAddColumn,
	ir.KindDropTable,
	ir.KindAlterColumn,
	ir.KindCreateTable,
	ir.KindDropColumn,
	ir.KindAddPrimaryKey,
	ir.KindAddUnique,
	ir.KindAddIndex,
	ir.KindAddForeignKey,
	slotAddIndexText,
	ir.KindAddCheck,
	ir.KindCreateView,
	ir.KindCreateSequence,
	ir.KindDropExtension,
}

// The two renames are the one asymmetry in that mirror, and the asymmetry is the point rather than a
// cost. Both are self-inverse, and a self-inverse kind preserves a mirror only at its exact center,
// which alter_column holds -- so these two cannot be mirrored and the rule they follow is stated
// instead: a rename establishes the name every operation after it uses, so it comes first going
// forward and ir.ReverseAll puts it last coming back, which is exactly where a rollback needs it.
// Forward, the object takes its target name and the rest of the list speaks that name; backward, the
// rest of the list speaks that name and the rename restores the old one at the end.
//
// Where each sits between the drops is decided by what the drops record. A dropped view's recorded
// body names the old table name, so drop_view goes above rename_table and its own inverse therefore
// lands below the rename back. A dropped check's recorded expression likewise names the old column,
// so drop_check goes above rename_column -- which is also what MySQL 8.0 requires. Everything else a
// drop records is a column list read off the renamed schema, so those go below it.

// set_comment is self-inverse too, and follows the renames' rule from the other end: it comes last
// going forward, after every table and column it may name has been created, added or renamed, so
// ir.ReverseAll puts it first coming back -- while each of those still exists under the name it
// names, before the drops and the renames back that the rollback then performs.

// alter_sequence is self-inverse and follows set_comment's rule for a simpler reason: the sequence it
// restates exists on both sides of the diff, so nothing this differ emits creates, drops or renames
// it, and it can go last forward and so first coming back.

// order is every operation this differ emits, in the order it emits them.
var order = slices.Concat(
	core[:3],
	[]ir.Kind{ir.KindRenameTable},
	core[3:5],
	[]ir.Kind{ir.KindRenameColumn},
	core[5:],
	[]ir.Kind{ir.KindAlterSequence, ir.KindSetComment},
)

// neverEmitted names every operation this differ does not propose, and why it does not.
//
// Coverage is checked against this, so a twenty-first operation fails the suite until somebody
// decides which half it is in.
var neverEmitted = map[ir.Kind]string{
	ir.KindRaw: "engine SQL names a driver and has no inverse, so closing a gap with it would " +
		"abandon both of the claims a generated migration is supposed to keep",
	ir.KindDataCopy:      rowless,
	ir.KindDataBackfill:  rowless,
	ir.KindDataTransform: rowless,
}

// rowless is why a differ proposes no data operation: the two schemas it compares hold no rows.
const rowless = "a differ compares two schemas, and a schema holds no rows for a data operation " +
	"to write"

// emit records one operation under its own kind, which is what puts it in the right place.
func (d *differ) emit(op ir.Operation) {
	d.buckets[slotOf(op)] = append(d.buckets[slotOf(op)], op)
}

// operations returns everything emitted, in order, and nothing at all for two schemas that agree.
func (d *differ) operations() ir.Operations {
	var ops ir.Operations

	for _, kind := range order {
		ops = append(ops, d.buckets[kind]...)
	}

	return ops
}
