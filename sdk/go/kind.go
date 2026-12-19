package migr

import "slices"

// Kind names one operation in the IR vocabulary, spelled as docs/ir.md spells it.
type Kind string

// The operation set, in the order docs/ir.md §7.1 lists it.
const (
	KindCreateTable     Kind = "create_table"
	KindDropTable       Kind = "drop_table"
	KindRenameTable     Kind = "rename_table"
	KindAddColumn       Kind = "add_column"
	KindDropColumn      Kind = "drop_column"
	KindRenameColumn    Kind = "rename_column"
	KindAlterColumn     Kind = "alter_column"
	KindAddIndex        Kind = "add_index"
	KindDropIndex       Kind = "drop_index"
	KindAddForeignKey   Kind = "add_foreign_key"
	KindDropForeignKey  Kind = "drop_foreign_key"
	KindAddUnique       Kind = "add_unique"
	KindDropUnique      Kind = "drop_unique"
	KindAddCheck        Kind = "add_check"
	KindDropCheck       Kind = "drop_check"
	KindAddPrimaryKey   Kind = "add_primary_key"
	KindDropPrimaryKey  Kind = "drop_primary_key"
	KindCreateView      Kind = "create_view"
	KindDropView        Kind = "drop_view"
	KindSetComment      Kind = "set_comment"
	KindCreateSequence  Kind = "create_sequence"
	KindDropSequence    Kind = "drop_sequence"
	KindAlterSequence   Kind = "alter_sequence"
	KindCreateExtension Kind = "create_extension"
	KindDropExtension   Kind = "drop_extension"
	KindRaw             Kind = "raw"
	KindDataCopy        Kind = "data_copy"
	KindDataBackfill    Kind = "data_backfill"
	KindDataTransform   Kind = "data_transform"
)

// kinds lists every operation in the order docs/ir.md §7.1 declares them.
var kinds = []Kind{
	KindCreateTable, KindDropTable, KindRenameTable,
	KindAddColumn, KindDropColumn, KindRenameColumn, KindAlterColumn,
	KindAddIndex, KindDropIndex,
	KindAddForeignKey, KindDropForeignKey,
	KindAddUnique, KindDropUnique,
	KindAddCheck, KindDropCheck,
	KindAddPrimaryKey, KindDropPrimaryKey,
	KindCreateView, KindDropView,
	KindSetComment,
	KindCreateSequence, KindDropSequence, KindAlterSequence,
	KindCreateExtension, KindDropExtension,
	KindRaw,
	KindDataCopy, KindDataBackfill, KindDataTransform,
}

// dataKinds are the operations irVersion 2 added, every one of which writes rows rather than schema.
var dataKinds = []Kind{KindDataCopy, KindDataBackfill, KindDataTransform}

// version4Kinds are the operations irVersion 4 added, each an object the earlier versions recorded as unrepresentable.
var version4Kinds = []Kind{
	KindSetComment, KindCreateSequence, KindDropSequence, KindAlterSequence,
	KindCreateExtension, KindDropExtension,
}

// Since returns the irVersion that first carries this kind, which an engine must state to read it.
func (k Kind) Since() int {
	switch {
	case slices.Contains(version4Kinds, k):
		return 4
	case slices.Contains(dataKinds, k):
		return 2
	}

	return 1
}

// noTransactionSince is the irVersion that first carries raw's no_transaction.
const noTransactionSince = 3

// fieldsSince4 is the irVersion that first carries comments and an index's keys, where and unique.
const fieldsSince4 = 4

// since returns the oldest irVersion that carries one operation, which a field can raise above its kind's.
func since(op Operation) int {
	switch raw := op.(type) {
	case Raw:
		if raw.NoTransaction {
			return noTransactionSince
		}
	case *Raw:
		if raw != nil && raw.NoTransaction {
			return noTransactionSince
		}
	}

	if raisedTo4(op) != "" {
		return fieldsSince4
	}

	return op.Kind().Since()
}

// raisedTo4 names what an operation of an older kind carries that irVersion 4 added, or nothing.
func raisedTo4(op Operation) string {
	switch {
	case carriesComment(op):
		return "a comment"
	case extendedIndex(op):
		return "keys, where or unique"
	case carriesGenerated(op):
		return "a generated column"
	case carriesIdentity(op):
		return "an identity column"
	}

	return ""
}

// extendedIndex reports an add_index, or a drop_index's record, using what irVersion 4 added, as both value and pointer.
func extendedIndex(op Operation) bool {
	switch o := op.(type) {
	case AddIndex:
		return o.Def().extended()
	case *AddIndex:
		return o != nil && o.Def().extended()
	case DropIndex:
		return o.From != nil && o.From.extended()
	case *DropIndex:
		return o != nil && o.From != nil && o.From.extended()
	default:
		return false
	}
}

// Kinds returns every operation kind, in declaration order.
func Kinds() []Kind {
	return slices.Clone(kinds)
}

// Valid reports whether a kind is part of the operation set.
func (k Kind) Valid() bool {
	return slices.Contains(kinds, k)
}

// String returns the kind's wire name.
func (k Kind) String() string {
	return string(k)
}
