//go:build integration

package mysql

import (
	"strconv"
	"testing"

	"github.com/tosunlab/migr/internal/ir"
)

func TestSequencesRoundTripIncludingBareAndDescending(t *testing.T) {
	eachServer(t, func(t *testing.T, s server, c *mysqlConn) {
		for name, def := range map[string]ir.SequenceDef{
			"bare takes every neutral default":  {},
			"descending to the engine's lowest": {Increment: new(int64(-1))},
			"fully stated and cycling": {Start: new(int64(1000)), Increment: new(int64(5)),
				Min: new(int64(10)), Max: new(int64(5000)), Cache: new(int64(50)), Cycle: true},
		} {
			t.Run(name, func(t *testing.T) {
				sequence := uniqueName(t)

				dropLater(t, c, sequence)
				drop(t.Context(), c, sequence)

				create := ir.CreateSequence{Sequence: sequence, SequenceDef: def}
				if !c.Capabilities().Resolve(create).Allowed() {
					checkSequenceRefused(t, c, create)

					return
				}

				checkSequenceRoundTrip(t, c, sequence, def)
			})
		}
	})
}

// checkSequenceRoundTrip creates a sequence, reads it back equal, and rebuilds it from what a drop recorded.
func checkSequenceRoundTrip(t *testing.T, c *mysqlConn, sequence string, def ir.SequenceDef) {
	t.Helper()

	applyOps(t, c, ir.Operations{ir.CreateSequence{Sequence: sequence, SequenceDef: def}})

	snapshot := introspect(t, c)
	if _, isTable := snapshot.Table(sequence); isTable {
		t.Errorf("the sequence read back as a table, which a differ would propose dropping")
	}

	got, held := snapshot.Sequence(sequence)
	if !held {
		t.Fatalf("the snapshot holds no sequence %q", sequence)
	}

	if got.Beyond != nil {
		t.Errorf("the sequence is marked beyond %q", got.Beyond.Detail)
	}

	if !got.SequenceDef.Equal(def) {
		t.Errorf("the sequence read back as %+v, which is not equal to the %+v written", got, def)
	}

	drop := ir.DropSequence{Sequence: sequence, From: &got.SequenceDef}
	applyOps(t, c, ir.Operations{drop})

	back, err := drop.Reverse()
	if err != nil {
		t.Fatalf("deriving the inverse of dropping the sequence: %v", err)
	}

	applyOps(t, c, ir.Operations{back})

	if again, _ := introspect(t, c).Sequence(sequence); !again.Equal(got) {
		t.Errorf("the sequence rebuilt from its recorded definition read back as %+v, want %+v",
			again, got)
	}
}

// checkSequenceRefused asserts a sequence the verdict refuses also fails to compile, the two agreeing.
func checkSequenceRefused(t *testing.T, c *mysqlConn, op ir.CreateSequence) {
	t.Helper()

	if _, err := c.Expand(t.Context(), op); err == nil {
		t.Error("the verdict refuses a sequence and the session builds one anyway")
	}
}

func TestAZeroIncrementSequenceReadsBackMarkedBeyond(t *testing.T) {
	eachServer(t, func(t *testing.T, s server, c *mysqlConn) {
		if c.version.variant != MariaDB {
			t.Skip("only MariaDB has stand-alone sequences")
		}

		sequence := uniqueName(t) + "_seq"

		dropLater(t, c, sequence)
		drop(t.Context(), c, sequence)
		exec(t, c, "CREATE SEQUENCE "+quote(sequence)+" INCREMENT BY 0")

		snapshot := introspect(t, c)
		if err := snapshot.Validate(); err != nil {
			t.Fatalf("the snapshot of a database holding a zero-increment sequence does not "+
				"validate, so the whole introspection fails: %v", err)
		}

		got, held := snapshot.Sequence(sequence)
		if !held {
			t.Fatalf("the snapshot holds no sequence %q", sequence)
		}

		if got.Beyond == nil {
			t.Error("the zero-increment sequence is not marked unrepresentable")
		}
	})

	t.Log("Measured on 11.4: CREATE SEQUENCE ... INCREMENT BY 0 is legal and draws with")
	t.Log("auto_increment_increment at run time, reading back increment 0 -- which Snapshot.Validate")
	t.Log("forbids, so it is marked Beyond, the way a NOCACHE sequence is, to describe the database.")
}

func TestAlterSequenceLeavesTheReachedValueWhereItIs(t *testing.T) {
	eachServer(t, func(t *testing.T, s server, c *mysqlConn) {
		sequence := uniqueName(t)

		dropLater(t, c, sequence)
		drop(t.Context(), c, sequence)

		create := ir.CreateSequence{Sequence: sequence, SequenceDef: ir.SequenceDef{
			Start: new(int64(1)), Increment: new(int64(1)), Min: new(int64(1)),
			Max: new(int64(100000)), Cache: new(int64(1))}}

		if !c.Capabilities().Resolve(create).Allowed() {
			checkSequenceRefused(t, c, create)

			return
		}

		applyOps(t, c, ir.Operations{create})

		for want := int64(1); want <= 3; want++ {
			if got := drawOne(t, c, sequence); got != want {
				t.Fatalf("the %d%s draw returned %d", want, "th", got)
			}
		}

		applyOps(t, c, ir.Operations{ir.AlterSequence{Sequence: sequence, Set: ir.SequenceDef{
			Start: new(int64(500)), Increment: new(int64(1)), Min: new(int64(1)),
			Max: new(int64(200000)), Cache: new(int64(1))}, From: &create.SequenceDef}})

		if got := drawOne(t, c, sequence); got != 4 {
			t.Errorf("after ALTER SEQUENCE ... START WITH 500 the next value was %d, want 4: the "+
				"value the sequence has reached must stay where it is", got)
		}
	})

	t.Log("Measured on 11.4: ALTER SEQUENCE ... START WITH sets the recorded start a RESTART would")
	t.Log("use and does not move next_not_cached_value, so a restate continues the counter rather")
	t.Log("than rewinding it. This is why alter_sequence never spells RESTART.")
}

// drawOne takes the next value of a sequence, which only MariaDB has a NEXTVAL for.
func drawOne(t *testing.T, c *mysqlConn, sequence string) int64 {
	t.Helper()

	drawn := read(t, c, "SELECT NEXTVAL("+quote(sequence)+")")
	if len(drawn) != 1 {
		t.Fatalf("drawing from %q returned %d rows", sequence, len(drawn))
	}

	value, err := strconv.ParseInt(drawn[0], 10, 64)
	if err != nil {
		t.Fatalf("the drawn value %q is not a number: %v", drawn[0], err)
	}

	return value
}
