package postgres

import (
	"context"
	"testing"

	"github.com/jackc/pglogrepl"
)

// emptyTransactions is how many other tables' empty transactions come before the change: two capped peeks' worth.
const emptyTransactions = peekRows

func TestACappedPeekOfOnlyEmptyTransactionsReadsOnToTheChangeBehindThem(t *testing.T) {
	var slot []decoded
	for i := range emptyTransactions {
		slot = append(slot, transaction(uint64(200+2*i))...)
	}

	last := uint64(200 + 2*emptyTransactions)
	slot = append(slot, transaction(last, relationMessage(peopleColumns...), insert(s("1"), s("a"), nil))...)

	peek := func(_ context.Context, _ pglogrepl.LSN, limit int) ([]decoded, error) {
		return slot[:min(limit, len(slot))], nil
	}

	stream := &slotStream{decoder: newDecoder("people", peopleColumns, peopleKey, 100)}

	got, err := stream.read(context.Background(), pglogrepl.LSN(last), peek)
	if err != nil {
		t.Fatalf("read: %v", err)
	}

	if len(got.changes) != 1 || got.through != pglogrepl.LSN(last) {
		t.Errorf("the read handed over %d changes through %s, want the 1 insert through %s",
			len(got.changes), got.through, pglogrepl.LSN(last))
		t.Log("PostgreSQL 14 and older send every other table's transaction as an empty begin and commit.")
		t.Log("A capped peek holding only those handed over no changes, which the cutover's catch-up and an")
		t.Log("unattended run read as caught up, swapping in a copy without the changes past the cap.")
	}
}
