package zerodowntime

import (
	"cmp"
	"slices"
	"time"
)

// WitnessRows is how many rows the witness table holds, a table no case touches.
const WitnessRows = 10_000

// witnessReaders is how many clients read the witness table; none writes, since on SQLite a write to any table queues behind a migration's.
const witnessReaders = 4

// witnessed is the load the witness table is worked by while a direction runs: reads, which no lock elsewhere can hold up.
func witnessed(table string) worked {
	return worked{table: table, rows: WitnessRows, readers: witnessReaders}
}

// held is a client query and how much of its wait a stall the witnesses saw explains.
type held struct {
	// waited is how long the query waited.
	waited time.Duration
	// stall is the longest any witness query waited inside the same interval.
	stall time.Duration
	// query says what it was, for a report.
	query string
}

// unexplained is the part of the wait no stall explains, which only a lock can account for.
func (h held) unexplained() time.Duration {
	return h.waited - h.stall
}

// attribute returns the client query whose wait a concurrent stall explains least of: the one a lock held longest.
func attribute(clients, witnesses []sample) held {
	witnesses = slices.Clone(witnesses)
	slices.SortFunc(witnesses, func(a, b sample) int { return cmp.Compare(a.start, b.start) })

	var longest time.Duration
	for _, w := range witnesses {
		longest = max(longest, w.end-w.start)
	}

	var worst held

	for _, c := range clients {
		h := held{waited: c.end - c.start, stall: stallDuring(witnesses, longest, c.start, c.end), query: c.query}
		if worst.query == "" || h.unexplained() > worst.unexplained() {
			worst = h
		}
	}

	return worst
}

// stallDuring is the longest any witness query, sorted by start and none longer than longest, waited between from and to.
func stallDuring(witnesses []sample, longest, from, to time.Duration) time.Duration {
	first, _ := slices.BinarySearchFunc(witnesses, from-longest, func(w sample, at time.Duration) int {
		return cmp.Compare(w.start, at)
	})

	var stall time.Duration

	for _, w := range witnesses[first:] {
		if w.start > to {
			break
		}

		stall = max(stall, min(w.end, to)-max(w.start, from))
	}

	return stall
}
