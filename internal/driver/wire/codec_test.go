package wire

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/tosunlab/migr/internal/capability"
	"github.com/tosunlab/migr/internal/capture"
	"github.com/tosunlab/migr/internal/checksum"
	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/history"
	"github.com/tosunlab/migr/internal/ir"
)

func TestAnOperationRoundTripsThroughItsCanonicalForm(t *testing.T) {
	op := ir.Raw{Driver: "postgres", SQL: "ANALYZE users"}

	encoded, err := EncodeOp(op)
	if err != nil {
		t.Fatalf("EncodeOp: %v", err)
	}

	back, err := DecodeOp(encoded)
	if err != nil {
		t.Fatalf("DecodeOp: %v", err)
	}

	if back.Kind() != op.Kind() {
		t.Errorf("round-tripped a %s as a %s", op.Kind(), back.Kind())
	}
}

func TestEveryVerdictShapeRoundTrips(t *testing.T) {
	tests := map[string]capability.Verdict{
		"native":                capability.Native(capability.BriefExclusive),
		"emulated":              capability.Emulated("table rebuild", capability.TableRewrite),
		"unsupported":           capability.Unsupported("this engine has no sequences"),
		"native with condition": capability.Native(capability.TableRewrite).Unless(capability.LockFree, "the table is empty"),
		"referencing":           capability.Native(capability.BriefExclusive).Referencing(capability.LockFree),
	}

	for name, want := range tests {
		t.Run(name, func(t *testing.T) {
			got := VerdictOf(want).Value()

			if got.Support() != want.Support() || got.Lock() != want.Lock() {
				t.Errorf("support/lock round-tripped as %s/%s, want %s/%s", got.Support(), got.Lock(), want.Support(), want.Lock())
			}

			if got.Strategy() != want.Strategy() || got.Reason() != want.Reason() {
				t.Errorf("strategy/reason round-tripped as %q/%q, want %q/%q", got.Strategy(), got.Reason(), want.Strategy(), want.Reason())
			}

			if got.Condition() != want.Condition() || got.Lowest() != want.Lowest() {
				t.Errorf("condition/lowest round-tripped as %q/%s, want %q/%s", got.Condition(), got.Lowest(), want.Condition(), want.Lowest())
			}

			if got.Referenced() != want.Referenced() {
				t.Errorf("referenced round-tripped as %s, want %s", got.Referenced(), want.Referenced())
			}
		})
	}
}

func TestAHistoryRecordRoundTripsThroughItsWireForm(t *testing.T) {
	sum, err := checksum.Of([]byte("the source"), ir.Operations{ir.Raw{Driver: "postgres", SQL: "SELECT 1"}})
	if err != nil {
		t.Fatalf("building a checksum: %v", err)
	}

	want := history.Record{
		Batch: 3, Ordinal: 2, Version: "20260101T000000", Name: "add_users",
		Direction: ir.Up, Outcome: history.Applied, Checksum: sum,
		AppliedAt: time.Unix(1700000000, 123).UTC(), Duration: 5 * time.Millisecond,
		Driver: "postgres", Runtime: "go", EngineVersion: "1.2.3", IRVersion: 4,
	}

	got, err := RecordOf(want).Value()
	if err != nil {
		t.Fatalf("round-tripping a record: %v", err)
	}

	if got.Checksum != want.Checksum {
		t.Errorf("checksum round-tripped as %s, want %s", got.Checksum, want.Checksum)
	}

	if got.Duration != want.Duration || !got.AppliedAt.Equal(want.AppliedAt) {
		t.Errorf("duration/applied-at round-tripped as %s/%s, want %s/%s", got.Duration, got.AppliedAt, want.Duration, want.AppliedAt)
	}

	if got.Version != want.Version || got.Outcome != want.Outcome || got.Direction != want.Direction {
		t.Errorf("identity round-tripped as %s/%s/%s", got.Version, got.Outcome, got.Direction)
	}
}

func TestADataChunkRoundTripsThroughItsWireForm(t *testing.T) {
	slice := driver.Slice{Op: ir.Raw{Driver: "postgres", SQL: "UPDATE t SET x = 1"}, Key: []string{"id"}, After: []string{"42"}, Rows: 1000}

	encoded, err := SliceOf(slice)
	if err != nil {
		t.Fatalf("SliceOf: %v", err)
	}

	got, err := encoded.Value()
	if err != nil {
		t.Fatalf("Slice.Value: %v", err)
	}

	if got.Rows != slice.Rows || got.Op.Kind() != slice.Op.Kind() || len(got.After) != 1 || got.After[0] != "42" {
		t.Errorf("a chunk did not round-trip: %+v", got)
	}
}

func TestAShadowRoundTripsThroughItsWireForm(t *testing.T) {
	shadow := driver.Shadow{Table: "users", Shadow: "users_new", Retired: "users_old", Key: []string{"id"},
		Ops: ir.Operations{ir.Raw{Driver: "mysql", SQL: "SELECT 1"}}}

	encoded, err := ShadowOf(shadow)
	if err != nil {
		t.Fatalf("ShadowOf: %v", err)
	}

	got, err := encoded.Value()
	if err != nil {
		t.Fatalf("Shadow.Value: %v", err)
	}

	if got.Table != shadow.Table || got.Shadow != shadow.Shadow || got.Retired != shadow.Retired || len(got.Ops) != 1 {
		t.Errorf("a shadow did not round-trip: %+v", got)
	}
}

func TestAReplicaLagRoundTripsWithItsReason(t *testing.T) {
	lags := []driver.Lag{
		{Replica: "replica-1", Behind: 2 * time.Second},
		{Replica: "replica-2", Err: errors.New("the replica is unreachable")},
	}

	got := Values(LagsOf(lags))

	if got[0].Behind != 2*time.Second || got[0].Err != nil {
		t.Errorf("a known lag did not round-trip: %+v", got[0])
	}

	if got[1].Known() || got[1].Err.Error() != "the replica is unreachable" {
		t.Errorf("an unknown lag did not round-trip: %+v", got[1])
	}
}

func TestACaptureBatchRoundTrips(t *testing.T) {
	value := "7"
	batch := capture.Batch{
		Changes: []capture.Change{{Kind: capture.Update, Table: "users", Columns: []string{"id", "n"}, Row: []*string{&value, nil}, Partial: true}},
		Through: capture.Position("0/16B3C50"),
		Behind:  250 * time.Millisecond,
	}

	got := BatchResult{Batch: BatchOf(batch)}

	back := roundTrip(t, got).Batch.Value()

	if back.Through != batch.Through || back.Behind != batch.Behind || len(back.Changes) != 1 {
		t.Fatalf("a batch did not round-trip: %+v", back)
	}

	if back.Changes[0].Kind != capture.Update || *back.Changes[0].Row[0] != "7" || back.Changes[0].Row[1] != nil {
		t.Errorf("a change did not round-trip: %+v", back.Changes[0])
	}
}

func TestSentinelErrorsRoundTripThroughTheRegistry(t *testing.T) {
	tests := map[string]error{
		"unsupported":            driver.ErrUnsupported,
		"not read only":          driver.ErrNotReadOnly,
		"needs session":          driver.ErrNeedsSession,
		"lock timeout":           driver.ErrLockTimeout,
		"statement lock timeout": driver.ErrStatementLockTimeout,
		"no table":               history.ErrNoTable,
		"corrupt":                history.ErrCorrupt,
		"incomplete":             history.ErrIncomplete,
		"capture unsupported":    capture.ErrUnsupported,
		"irreversible":           ir.ErrIrreversible,
	}

	for name, sentinel := range tests {
		t.Run(name, func(t *testing.T) {
			wrapped := errors.Join(errors.New("something failed"), sentinel)

			got := ErrorFrom(ToRPCError(context.Background(), wrapped))
			if !errors.Is(got, sentinel) {
				t.Errorf("the decoded error does not match its sentinel: %v", got)
			}
		})
	}
}

func TestTypedErrorsRoundTripWithTheirFields(t *testing.T) {
	t.Run("unsupported", func(t *testing.T) {
		original := driver.Unsupported("sqlite", ir.KindCreateSequence, "SQLite has no stand-alone sequence")

		got := ErrorFrom(ToRPCError(context.Background(), original))

		var refusal *driver.UnsupportedError
		if !errors.As(got, &refusal) {
			t.Fatalf("the decoded error is not an UnsupportedError: %v", got)
		}

		if refusal.Driver != "sqlite" || refusal.Kind != ir.KindCreateSequence || refusal.Reason == "" {
			t.Errorf("the typed error lost its fields: %+v", refusal)
		}

		if got.Error() != original.Error() {
			t.Errorf("the message changed: %q, want %q", got.Error(), original.Error())
		}
	})

	t.Run("needs session", func(t *testing.T) {
		original := driver.NeedsSession("sqlite", ir.KindAlterColumn, "it reads the table definition first")

		got := ErrorFrom(ToRPCError(context.Background(), original))

		var needs *driver.NeedsSessionError
		if !errors.As(got, &needs) {
			t.Fatalf("the decoded error is not a NeedsSessionError: %v", got)
		}

		if needs.Driver != "sqlite" || needs.Kind != ir.KindAlterColumn {
			t.Errorf("the typed error lost its fields: %+v", needs)
		}

		if !errors.Is(got, driver.ErrNeedsSession) {
			t.Error("errors.Is no longer finds ErrNeedsSession")
		}
	})

	t.Run("lock busy keeps its remedy", func(t *testing.T) {
		original := &driver.LockBusyError{Driver: "postgres", Wait: 30 * time.Second,
			Holder: &driver.LockHolder{Process: "pid 42", Measured: "session age", Elapsed: time.Minute}, Err: driver.ErrLockTimeout}

		got := ErrorFrom(ToRPCError(context.Background(), original))

		var busy *driver.LockBusyError
		if !errors.As(got, &busy) {
			t.Fatalf("the decoded error is not a LockBusyError: %v", got)
		}

		if busy.Driver != "postgres" || busy.Wait != 30*time.Second || busy.Holder == nil || busy.Holder.Process != "pid 42" {
			t.Errorf("the typed error lost its fields: %+v", busy)
		}

		if !errors.Is(got, driver.ErrLockTimeout) {
			t.Error("errors.Is no longer finds ErrLockTimeout")
		}
	})
}

// roundTrip marshals a value and reads it back, so a test holds only the wire-decoded copy.
func roundTrip[T any](t *testing.T, v T) T {
	t.Helper()

	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshaling: %v", err)
	}

	var out T
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("unmarshalling: %v", err)
	}

	return out
}
