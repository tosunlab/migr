package ir

import (
	"slices"
	"strings"
)

// Kind names one operation in the IR vocabulary.
type Kind string

// The operation set. Adding one is the five-part change in CLAUDE.md invariant #4.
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

// kinds lists every operation in the order CLAUDE.md §4.1 declares them.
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

// DataKinds returns every operation that writes rows rather than schema, as a copy.
func DataKinds() []Kind {
	return slices.Clone(dataKinds)
}

// Since returns the irVersion that first carries this kind, which a document must state to hold it.
func (k Kind) Since() int {
	switch {
	case slices.Contains(version4Kinds, k):
		return 4
	case slices.Contains(dataKinds, k):
		return 2
	}

	return 1
}

// Kinds returns every operation kind, in declaration order.
func Kinds() []Kind {
	return slices.Clone(kinds)
}

// destructiveKinds lists the operations some payload of which can lose data, in declaration order.
//
// A kind rather than a verdict, because alter_column is destructive only when it retypes and this
// is the set an operator may permit by name. Destructive() on each operation is still what decides
// one, and a test holds this list to that method over the whole fixture set -- so a twenty-first
// destructive operation fails rather than being quietly unlistable.
var destructiveKinds = []Kind{
	KindDropTable, KindDropColumn, KindAlterColumn, KindDropView, KindDropSequence,
	KindDropExtension, KindRaw, KindDataTransform,
}

// DestructiveKinds returns every operation kind that can lose data, in declaration order, as a copy.
func DestructiveKinds() []Kind {
	return slices.Clone(destructiveKinds)
}

// CanDestroy reports whether some payload of this kind loses data, which is not whether one does.
func (k Kind) CanDestroy() bool {
	return slices.Contains(destructiveKinds, k)
}

// Valid reports whether a kind is part of the operation set.
func (k Kind) Valid() bool {
	return slices.Contains(kinds, k)
}

// String returns the kind's wire name.
func (k Kind) String() string {
	return string(k)
}

// joinKinds renders the whole operation set for an error message.
func joinKinds() string {
	names := make([]string, len(kinds))
	for i, k := range kinds {
		names[i] = string(k)
	}

	return strings.Join(names, ", ")
}
