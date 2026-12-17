//go:build integration

package postgres

import (
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

func TestAStandAloneSequenceReadsBackEqual(t *testing.T) {
	cases := map[string]ir.SequenceDef{
		"bare":    {},
		"stated":  {Start: new(int64(1000)), Increment: new(int64(5)), Max: new(int64(999999)), Cache: new(int64(20)), Cycle: true},
		"descend": {Increment: new(int64(-1))},
	}

	eachMajor(t, func(t *testing.T, session *pgConn) {
		for name, def := range cases {
			apply(t, session, ir.Operations{ir.CreateSequence{Sequence: name, SequenceDef: def}})
		}

		snapshot := introspect(t, session)

		for name, def := range cases {
			read, held := snapshot.Sequence(name)
			if !held {
				t.Errorf("the sequence %q was not read back", name)

				continue
			}

			if !read.Equal(schema.Sequence{Name: name, SequenceDef: def}) {
				t.Errorf("%s read back as %+v, want it equal to %+v", name, read.SequenceDef, def)
			}

			if read.Beyond != nil {
				t.Errorf("a bigint sequence %q is marked beyond: %s", name, read.Beyond.Detail)
			}
		}
	})
}

func TestASerialAndIdentitySequenceAreNotReportedAsStandAlone(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		exec(t, session, `CREATE TABLE "t" ("id" serial PRIMARY KEY, `+
			`"n" bigint GENERATED ALWAYS AS IDENTITY)`)
		apply(t, session, ir.Operations{ir.CreateSequence{Sequence: "standalone"}})

		sequences := introspect(t, session).Sequences
		if len(sequences) != 1 || sequences[0].Name != "standalone" {
			t.Errorf("the snapshot holds %+v, want only the stand-alone sequence", sequences)
			t.Log("A serial column's sequence and an identity column's sequence are owned by their")
			t.Log("column, which is already marked unrepresentable; neither is a stand-alone sequence.")
		}
	})
}

func TestAlterSequenceLeavesTheValueItHasReached(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		apply(t, session, ir.Operations{ir.CreateSequence{Sequence: "s"}})

		for range 5 {
			exec(t, session, `SELECT nextval('s')`)
		}

		apply(t, session, ir.Operations{ir.AlterSequence{Sequence: "s",
			Set: ir.SequenceDef{Increment: new(int64(10))}, From: &ir.SequenceDef{}}})

		var last int64
		if err := session.conn.QueryRow(t.Context(), `SELECT last_value FROM "s"`).Scan(&last); err != nil {
			t.Fatalf("reading last_value: %v", err)
		}

		if last != 5 {
			t.Errorf("alter_sequence moved the value the sequence had reached to %d, want it left at 5", last)
		}

		read, _ := introspect(t, session).Sequence("s")
		if read.Increment == nil || *read.Increment != 10 {
			t.Errorf("the new increment reads back as %+v", read.Increment)
		}
	})
}

func TestAlterSequenceExcludingTheReachedValueIsRefusedByPostgres(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		apply(t, session, ir.Operations{ir.CreateSequence{Sequence: "s"}})

		for range 5 {
			exec(t, session, `SELECT nextval('s')`)
		}

		err := applyOps(t, session, ir.Operations{ir.AlterSequence{Sequence: "s",
			Set: ir.SequenceDef{Min: new(int64(100))}, From: &ir.SequenceDef{}}})

		if err == nil || !strings.Contains(err.Error(), "MINVALUE") {
			t.Errorf("an alter whose new bound excludes the reached value was not refused: %v", err)
			t.Log("PostgreSQL errors (22023) rather than silently moving the sequence, so migr need")
			t.Log("not add a refusal of its own: the server's own error surfaces.")
		}
	})
}

func TestASequenceNarrowerThanInt64IsMarkedBeyond(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		exec(t, session, `CREATE SEQUENCE "small" AS smallint`)

		read, held := introspect(t, session).Sequence("small")
		if !held {
			t.Fatal("a smallint sequence was not read back")
		}

		if read.Beyond == nil || !strings.Contains(read.Beyond.Detail, "smallint") {
			t.Errorf("a smallint sequence is marked %v, want it named narrower than int64", read.Beyond)
		}
	})
}

func TestADroppedSequenceIsGoneAndRoundTrips(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		def := ir.SequenceDef{Start: new(int64(50)), Increment: new(int64(2)), Max: new(int64(100))}

		apply(t, session, ir.Operations{ir.CreateSequence{Sequence: "s", SequenceDef: def}})
		built := describeSchema(t, session)

		drop := ir.DropSequence{Sequence: "s", From: new(def)}
		apply(t, session, ir.Operations{drop})

		if _, held := introspect(t, session).Sequence("s"); held {
			t.Fatal("the dropped sequence is still there")
		}

		apply(t, session, ir.Operations{reverse(t, drop)})

		if rebuilt := describeSchema(t, session); rebuilt != built {
			t.Errorf("recreating the sequence from its recorded from did not reach the same schema:\n"+
				"--- built\n%s--- rebuilt\n%s", built, rebuilt)
		}
	})
}
