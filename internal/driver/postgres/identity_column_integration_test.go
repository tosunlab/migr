//go:build integration

package postgres

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// identityPair stages a source table of n keyed rows and an empty by_default identity target of the same shape.
func identityPair(t *testing.T, session *pgConn, n int) {
	t.Helper()

	apply(t, session, ir.Operations{
		ir.CreateTable{Table: "src", Columns: []ir.Column{
			{Name: "id", Type: probeType(t, "int64")},
			{Name: "label", Type: probeType(t, "string(40)")},
		}, PrimaryKey: []string{"id"}},
		ir.CreateTable{Table: "tickets", Columns: []ir.Column{
			{Name: "id", Type: probeType(t, "int64"), Identity: ir.IdentityByDefault},
			{Name: "label", Type: probeType(t, "string(40)")},
		}, PrimaryKey: []string{"id"}},
	})

	exec(t, session, `INSERT INTO "src" (id, label) SELECT g, 'row ' || g FROM generate_series(1, `+
		strconv.Itoa(n)+`) g`)
}

// nextTicketID inserts one row leaving its id to the counter and returns the id the counter gave.
func nextTicketID(t *testing.T, session *pgConn) int64 {
	t.Helper()

	var id int64
	if err := session.conn.QueryRow(t.Context(),
		`INSERT INTO "tickets" (label) VALUES ('after') RETURNING id`).Scan(&id); err != nil {
		t.Fatalf("a default insert after copying explicit ids collided: %v", err)
	}

	return id
}

func TestADataCopyLeavesAByDefaultIdentitySequencePastEveryValue(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		const n = 5
		identityPair(t, session, n)

		apply(t, session, ir.Operations{
			ir.DataCopy{From: "src", To: "tickets", Columns: []ir.CopyColumn{
				{From: "id", To: "id"}, {From: "label", To: "label"},
			}},
		})

		if id := nextTicketID(t, session); id <= n {
			t.Errorf("after copying ids 1..%d a default insert got %d, want one past %d: the "+
				"identity sequence was not left past the copied values", n, id, n)
		}
	})

	t.Log("PostgreSQL never advances an identity's counter for an insert that supplies the id, so")
	t.Log("without the copy's sequence-advance the next default insert would reuse 1 and collide.")
}

func TestAChunkedDataCopyLeavesAByDefaultIdentitySequencePastEveryValue(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		const n = 25
		identityPair(t, session, n)

		chunkThrough(t, session, ir.DataCopy{From: "src", To: "tickets", Columns: []ir.CopyColumn{
			{From: "id", To: "id"}, {From: "label", To: "label"},
		}}, []string{"id"}, 10)

		if id := nextTicketID(t, session); id <= n {
			t.Errorf("after copying ids 1..%d in chunks a default insert got %d, want one past %d",
				n, id, n)
		}
	})

	t.Log("The advance runs in the last chunk's own transaction, so a resumed run lands on the same")
	t.Log("value and an interrupted one leaves the counter where its committed rows left it.")
}

func TestCopyingANonPositiveIdLeavesTheCounterAtItsStartRatherThanFailing(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		apply(t, session, ir.Operations{
			ir.CreateTable{Table: "src", Columns: []ir.Column{
				{Name: "id", Type: probeType(t, "int64")},
				{Name: "label", Type: probeType(t, "string(40)")},
			}, PrimaryKey: []string{"id"}},
			ir.CreateTable{Table: "tickets", Columns: []ir.Column{
				{Name: "id", Type: probeType(t, "int64"), Identity: ir.IdentityByDefault},
				{Name: "label", Type: probeType(t, "string(40)")},
			}, PrimaryKey: []string{"id"}},
		})

		exec(t, session, `INSERT INTO "src" (id, label) VALUES (0, 'zero')`)

		apply(t, session, ir.Operations{
			ir.DataCopy{From: "src", To: "tickets", Columns: []ir.CopyColumn{
				{From: "id", To: "id"}, {From: "label", To: "label"},
			}},
		})

		if id := nextTicketID(t, session); id != 1 {
			t.Errorf("after copying id 0 a default insert got %d, want 1: the counter should sit at "+
				"its start, not be driven below its minimum", id)
		}
	})

	t.Log("A copied id below the sequence minimum (zero, for a counter that starts at one) must leave")
	t.Log("the counter alone rather than reach an out-of-bounds setval that fails the whole copy.")
}

func TestTheAdvanceNeverPullsASequenceBackwards(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		const n = 5
		identityPair(t, session, n)

		apply(t, session, ir.Operations{ir.DataCopy{From: "src", To: "tickets", Columns: []ir.CopyColumn{
			{From: "id", To: "id"}, {From: "label", To: "label"},
		}}})

		exec(t, session, `INSERT INTO "tickets" (label) SELECT 'ahead ' || g FROM generate_series(1, 3) g`)
		exec(t, session, advanceIdentity("tickets", []string{"id"}))

		if id := nextTicketID(t, session); id <= n+3 {
			t.Errorf("running the advance when the counter already leads pulled it back to %d, "+
				"want it still past %d", id, n+3)
		}
	})

	t.Log("Default inserts drove the counter past the copied maximum; the advance must then write")
	t.Log("nothing rather than setval back to that maximum, which is what keeps a concurrent nextval safe.")
}

func TestACopyIntoHostileNamesAdvancesTheIdentity(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		apply(t, session, ir.Operations{
			ir.CreateTable{Table: "sou'rce", Columns: []ir.Column{
				{Name: "i'd", Type: probeType(t, "int64")},
			}, PrimaryKey: []string{"i'd"}},
			ir.CreateTable{Table: "tick'ets", Columns: []ir.Column{
				{Name: "i'd", Type: probeType(t, "int64"), Identity: ir.IdentityByDefault},
			}, PrimaryKey: []string{"i'd"}},
		})

		exec(t, session, `INSERT INTO "sou'rce" ("i'd") SELECT g FROM generate_series(1, 4) g`)

		apply(t, session, ir.Operations{
			ir.DataCopy{From: "sou'rce", To: "tick'ets", Columns: []ir.CopyColumn{{From: "i'd", To: "i'd"}}},
		})

		var next int64
		if err := session.conn.QueryRow(t.Context(),
			`INSERT INTO "tick'ets" DEFAULT VALUES RETURNING "i'd"`).Scan(&next); err != nil {
			t.Fatalf("a default insert into a table named with a quote failed: %v", err)
		}

		if next <= 4 {
			t.Errorf("after copying 1..4 into a quoted-name table a default insert got %d, want past 4", next)
		}
	})

	t.Log("checkIdentifier admits a name holding a quote, so the advance must carry one whole rather")
	t.Log("than splice it into a template where it would terminate a literal or an identifier.")
}

func TestAnInsertBetweenChunksDoesNotCollideWithACommittedCopy(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		const n = 25
		identityPair(t, session, n)

		copyOp := ir.DataCopy{From: "src", To: "tickets", Columns: []ir.CopyColumn{
			{From: "id", To: "id"}, {From: "label", To: "label"},
		}}

		var sliced driver.Sliced

		if err := session.Transact(t.Context(), func(ctx context.Context) error {
			out, err := session.Chunk(ctx, driver.Slice{Op: copyOp, Key: []string{"id"}, Rows: 10})
			sliced = out

			return err
		}); err != nil {
			t.Fatalf("first chunk: %v", err)
		}

		if sliced.Done {
			t.Fatal("the first chunk of 10 over 25 rows should not have finished the copy")
		}

		if id := nextTicketID(t, session); id <= 10 {
			t.Errorf("a default insert between chunks got %d, want past the 10 ids the first chunk "+
				"committed: the counter is advanced per chunk, not only at the end", id)
		}
	})

	t.Log("The first chunk commits ids 1..10 and advances the counter in its own transaction, so an")
	t.Log("insert before the next chunk (a paced or interrupted run) takes an id past them, not one.")
}

func TestAnIdentityWithNonDefaultSequenceOptionsIsMarked(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		exec(t, session, `CREATE TABLE "custom" ("id" bigint GENERATED BY DEFAULT AS IDENTITY `+
			`(START WITH 1000 INCREMENT BY 5 CYCLE MAXVALUE 5000), "note" text)`)

		column := columnIn(t, tableIn(t, introspect(t, session), "custom"), "id")

		if column.Identity != schema.IdentityByDefault {
			t.Errorf("a non-default identity reads back identity %q, want by_default", column.Identity)
		}

		if column.Beyond == nil {
			t.Fatal("an identity with non-default sequence options is not marked, so a rebuild would " +
				"recreate it as start 1 increment 1")
		}

		for _, phrase := range []string{"start 1000", "increment 5", "maximum 5000", "cycle"} {
			if !strings.Contains(column.Beyond.Detail, phrase) {
				t.Errorf("the marker %q does not name %q", column.Beyond.Detail, phrase)
			}
		}
	})
}

func TestAnIdentityThatMerelyAdvancedIsNotMarked(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		apply(t, session, ir.Operations{
			ir.CreateTable{Table: "plain", Columns: []ir.Column{
				{Name: "id", Type: probeType(t, "int64"), Identity: ir.IdentityByDefault},
				{Name: "note", Type: probeType(t, "string(40)"), Nullable: true},
			}},
		})

		exec(t, session, `INSERT INTO "plain" (note) SELECT 'row ' || g FROM generate_series(1, 20) g`)

		column := columnIn(t, tableIn(t, introspect(t, session), "plain"), "id")
		if column.Beyond != nil {
			t.Errorf("a default identity whose counter merely advanced is marked %q: a last value is "+
				"not a sequence option", column.Beyond.Detail)
		}
	})
}

func TestBothIdentitiesReadBackExactlyAndOwnNoStandAloneSequence(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		apply(t, session, ir.Operations{
			ir.CreateTable{Table: "counters", Columns: []ir.Column{
				{Name: "d", Type: probeType(t, "int64"), Identity: ir.IdentityByDefault},
				{Name: "a", Type: probeType(t, "int32"), Identity: ir.IdentityAlways},
				{Name: "label", Type: probeType(t, "string(40)"), Nullable: true},
			}},
		})

		snapshot := introspect(t, session)
		table := tableIn(t, snapshot, "counters")

		for _, want := range []struct {
			name string
			kind schema.Identity
		}{
			{"d", schema.IdentityByDefault},
			{"a", schema.IdentityAlways},
		} {
			column := columnIn(t, table, want.name)

			if column.Identity != want.kind {
				t.Errorf("column %q reads back identity %q, want %q", want.name, column.Identity, want.kind)
			}

			if column.Beyond != nil {
				t.Errorf("identity column %q is marked beyond: %s", want.name, column.Beyond.Detail)
			}

			if column.Nullable || column.Default != nil {
				t.Errorf("identity column %q reads back nullable=%v default=%+v", want.name,
					column.Nullable, column.Default)
			}
		}

		if len(snapshot.Sequences) != 0 {
			t.Errorf("an identity's internal sequence surfaced as a stand-alone one: %+v",
				snapshot.Sequences)
		}

		for _, name := range []string{"d", "a"} {
			if columnIn(t, table, name).Beyond != nil {
				t.Errorf("an identity with default sequence options is marked beyond")
			}
		}
	})
}

func TestAnIdentityTableRoundTripsThroughItsReverse(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		create := ir.CreateTable{Table: "tickets", Columns: []ir.Column{
			{Name: "id", Type: probeType(t, "int64"), Identity: ir.IdentityByDefault},
			{Name: "title", Type: probeType(t, "string(255)")},
		}, PrimaryKey: []string{"id"}}

		apply(t, session, ir.Operations{create})

		column := columnIn(t, tableIn(t, introspect(t, session), "tickets"), "id")
		if column.Identity != schema.IdentityByDefault || column.Beyond != nil {
			t.Fatalf("the identity key reads back as %+v", column)
		}

		apply(t, session, reverseAll(t, ir.Operations{create}))

		if !introspect(t, session).Empty() {
			t.Error("reversing the create did not return the schema to its start")
		}
	})
}

func TestASerialColumnStaysMarkedAndIsNotReadAsIdentity(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		exec(t, session, `CREATE TABLE "legacy" ("id" serial PRIMARY KEY, "note" text)`)

		snapshot := introspect(t, session)
		column := columnIn(t, tableIn(t, snapshot, "legacy"), "id")

		if column.Identity != "" {
			t.Errorf("a serial column reads back as identity %q, want none", column.Identity)
		}

		if column.Beyond == nil || !strings.Contains(column.Beyond.Detail, "sequence") {
			t.Errorf("a serial column is marked %v, want a note its default draws from a sequence",
				column.Beyond)
		}

		if len(snapshot.Sequences) != 0 {
			t.Errorf("a serial's owned sequence surfaced as a stand-alone one: %+v", snapshot.Sequences)
		}
	})
}
