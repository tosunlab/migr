package wire

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/tosunlab/migr/internal/capture"
	"github.com/tosunlab/migr/internal/driver"
)

// Bug 4: an error that merely wraps a context error keeps its own sentinels and message through the registry.
func TestAContextWrappedDriverErrorKeepsItsSentinels(t *testing.T) {
	original := fmt.Errorf("catch-up overran the lock wait: %w: %w",
		driver.ErrStatementLockTimeout, context.DeadlineExceeded)

	got := ErrorFrom(ToRPCError(context.Background(), original))

	if !errors.Is(got, driver.ErrStatementLockTimeout) {
		t.Error("the decoded error lost ErrStatementLockTimeout")
	}

	if !errors.Is(got, context.DeadlineExceeded) {
		t.Error("the decoded error lost context.DeadlineExceeded")
	}

	if got.Error() != original.Error() {
		t.Errorf("the message changed: %q, want %q", got.Error(), original.Error())
	}
}

// Bug 4: a request the caller canceled is reported as a bare cancellation, which the host maps back.
func TestACanceledRequestsOwnErrorIsReportedAsCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	rpc := ToRPCError(ctx, context.Canceled)
	if rpc.Code != CodeCanceled {
		t.Fatalf("a canceled request encoded as code %d, want %d", rpc.Code, CodeCanceled)
	}

	if !errors.Is(ErrorFrom(rpc), context.Canceled) {
		t.Error("a canceled request did not decode back to context.Canceled")
	}
}

// Bug 9: non-UTF-8 values round-trip unchanged, carried as base64 where they are not valid UTF-8.
func TestNonUTF8ValuesSurviveTheWire(t *testing.T) {
	raw := string([]byte{0xff, 0xfe, 0x00, 0x80})

	t.Run("rows", func(t *testing.T) {
		rows := driver.Rows{Columns: []string{"c"}, Values: [][]*string{{&raw}}}
		back := roundTrip(t, RowsResult{Rows: RowsOf(rows)}).Rows.Value()

		if back.Values[0][0] == nil || *back.Values[0][0] != raw {
			t.Errorf("a row value was corrupted: %#v", back.Values)
		}
	})

	t.Run("query args", func(t *testing.T) {
		q := driver.Query{SQL: "SELECT ?", Args: []string{raw}}
		back := roundTrip(t, QueryParams{Query: QueryOf(q)}).Query.Value()

		if len(back.Args) != 1 || back.Args[0] != raw {
			t.Errorf("a query argument was corrupted: %#v", back.Args)
		}
	})

	t.Run("capture change", func(t *testing.T) {
		batch := capture.Batch{Changes: []capture.Change{{Kind: capture.Insert, Table: "t", Row: []*string{&raw}}}}
		back := roundTrip(t, BatchResult{Batch: BatchOf(batch)}).Batch.Value()

		if back.Changes[0].Row[0] == nil || *back.Changes[0].Row[0] != raw {
			t.Errorf("a captured row value was corrupted: %#v", back.Changes[0].Row)
		}
	})

	t.Run("chunk cursor", func(t *testing.T) {
		back := roundTrip(t, SlicedResult{Sliced: SlicedOf(driver.Sliced{Last: []string{raw}})}).Sliced.Value()

		if len(back.Last) != 1 || back.Last[0] != raw {
			t.Errorf("a chunk cursor value was corrupted: %#v", back.Last)
		}
	})
}

// A valid-UTF-8 value still crosses as a plain JSON string, so the common case is not base64-encoded.
func TestAValidValueStaysAPlainString(t *testing.T) {
	data, err := Str("users").MarshalJSON()
	if err != nil {
		t.Fatalf("marshaling: %v", err)
	}

	if string(data) != `"users"` {
		t.Errorf("a valid value marshaled as %s, want a plain string", data)
	}
}

// Risk 3: the writer refuses a message over the budget rather than wedging the stream for the reader.
func TestTheWriterRefusesAMessageOverTheBudget(t *testing.T) {
	w := newFrameWriter(&bytes.Buffer{})

	if err := w.write(make([]byte, MaxLine+1)); !errors.Is(err, ErrLineTooLong) {
		t.Fatalf("writing an oversized message returned %v, want ErrLineTooLong", err)
	}

	if err := w.write([]byte(`{"ok":true}`)); err != nil {
		t.Errorf("writing a normal message returned %v", err)
	}
}
