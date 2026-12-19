package driver

import (
	"context"
	"testing"

	"github.com/tosunlab/migr/internal/diff"
	"github.com/tosunlab/migr/internal/fold"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// An identity is held to the same round trip as a generated column: built from an operation, it reads
// back numbering itself the way it was asked to; a projection of that operation compares equal to the
// reading; the differ records the reading when it drops the table or column; and the drop's inverse,
// built from that record alone, reads back as the same schema.
//
// Each identity is tried as a key in create_table and added to a table that exists. Which apply is the
// driver's own declaration -- MySQL and SQLite keep any value an insert gives and refuse always, and
// only PostgreSQL adds one to a table that exists -- and a refused one must also fail to compile.

// identityTable is the table every identity is built on.
func (s Diff) identityTable() string { return s.Prefix + "_numbered" }

// identityKeyed is the table keyed on an identity, or on a plain key where the identity is added later.
func (s Diff) identityKeyed(t *testing.T, identity ir.Identity) ir.CreateTable {
	return ir.CreateTable{Table: s.identityTable(), Columns: []ir.Column{
		{Name: keyColumn, Type: parse(t, "int64"), Identity: identity},
		{Name: "title", Type: parse(t, "string(64)")},
	}, PrimaryKey: []string{keyColumn}}
}

// checkIdentityColumns builds each identity the driver declares, as a key and added, and diffs each away and back.
func (s Diff) checkIdentityColumns(t *testing.T) {
	for _, identity := range []ir.Identity{ir.IdentityByDefault, ir.IdentityAlways} {
		label := string(identity)

		s.checkIdentityWay(t, label+" key", nil, s.identityKeyed(t, identity), keyColumn, identity)

		added := ir.AddColumn{Table: s.identityTable(), Column: ir.Column{Name: "number",
			Type: parse(t, "int64"), Identity: identity}}
		s.checkIdentityWay(t, label+" added", ir.Operations{s.identityKeyed(t, "")}, added, "number", identity)
	}
}

// checkIdentityWay runs one way of building an identity, where the driver allows it, through the round trip.
func (s Diff) checkIdentityWay(t *testing.T, label string, setup ir.Operations, build ir.Operation,
	column string, identity ir.Identity,
) {
	t.Helper()

	s.clear(context.WithoutCancel(t.Context()))
	s.perform(t, label+" setup", setup)

	if !s.Conn.Capabilities().Resolve(build).Allowed() {
		if _, err := s.Driver.Compile(build); err == nil {
			t.Errorf("identity %s: the verdict refuses it and the compiler builds it anyway", label)
		}

		return
	}

	s.perform(t, "identity "+label, ir.Operations{build})

	built := s.read(t)
	s.checkIdentityRead(t, label, built, column, identity)
	s.checkIdentityProjected(t, label, built, append(setup, build))

	without := built.Canonical()
	without.Tables = withoutTable(without.Tables, s.identityTable())

	away := s.proposed(t, "identity "+label+" away", built, without, diff.Renames{})
	s.perform(t, "dropping the identity "+label+" table", away)

	back, err := ir.ReverseAll(away)
	if err != nil {
		t.Fatalf("deriving the inverse of dropping the identity %s table: %v", label, err)
	}

	s.perform(t, "rebuilding the identity "+label+" table from its recorded definition", back)
	s.compare(t, "rebuilding the identity "+label+" table from its recorded definition", built)
}

// checkIdentityRead asserts the engine read the column back numbering itself as asked, and as nothing else.
func (s Diff) checkIdentityRead(t *testing.T, label string, built schema.Snapshot, column string,
	identity ir.Identity,
) {
	t.Helper()

	table, _ := built.Table(s.identityTable())

	held, ok := table.Column(column)
	if !ok || held.Identity != identity || held.Nullable || held.Default != nil || held.Generated != nil ||
		held.Beyond != nil {
		t.Errorf("the identity %s column read back as %+v", label, held)
	}
}

// checkIdentityProjected asserts the operations folded forward are the schema this engine read them back as.
func (s Diff) checkIdentityProjected(t *testing.T, label string, built schema.Snapshot, ops ir.Operations) {
	t.Helper()

	projected, unfoldable := fold.Forward(schema.Snapshot{}, ops)
	for _, one := range unfoldable {
		t.Fatalf("the identity %s operations will not fold: %s", label, one.Describe())
	}

	proposed, refused := diff.Diff(built, fold.Comparable(built, projected), diff.Renames{})
	if len(proposed) > 0 || len(refused) > 0 {
		t.Errorf("a projection of the identity %s operations proposes %v and refuses %v against this "+
			"engine's reading of them\n\nprojected:\n%s\n\nlive:\n%s", label, proposed, refused,
			render(t, projected), render(t, built))
	}
}

// withoutTable returns a table list with one table left out.
func withoutTable(tables []schema.Table, name string) []schema.Table {
	kept := make([]schema.Table, 0, len(tables))

	for _, table := range tables {
		if table.Name != name {
			kept = append(kept, table)
		}
	}

	return kept
}
