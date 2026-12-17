package migr

import (
	"context"
	"errors"
	"fmt"
	"math"
)

// SequenceDef is how a sequence counts, every absent attribute taking its neutral default rather than an engine's.
type SequenceDef struct {
	// Start is the first value it hands out, absent for min ascending and max descending.
	Start *int64 `json:"start,omitempty,string"`
	// Increment is the step between values, absent for 1 and never 0.
	Increment *int64 `json:"increment,omitempty,string"`
	// Min is the lowest value, absent for 1 ascending and for the engine's lowest descending.
	Min *int64 `json:"min,omitempty,string"`
	// Max is the highest value, absent for the engine's highest ascending and for -1 descending.
	Max *int64 `json:"max,omitempty,string"`
	// Cache is how many values a session reserves at once, absent for 1.
	Cache *int64 `json:"cache,omitempty,string"`
	// Cycle wraps past the last value to the first rather than failing.
	Cycle bool `json:"cycle,omitempty"`
}

// Count returns a pointer to a sequence attribute's value, which SequenceDef carries by pointer so an absent one is distinct.
func Count(value int64) *int64 {
	return &value
}

// ascending reports whether the sequence counts up, which decides what an absent bound means.
func (d SequenceDef) ascending() bool {
	return d.Increment == nil || *d.Increment > 0
}

// effectiveMin is the lowest value, which the engine's own lowest states as -2^63 or as leaving it out.
func (d SequenceDef) effectiveMin() *int64 {
	switch {
	case d.ascending():
		if d.Min != nil {
			return d.Min
		}

		return Count(1)
	case d.Min != nil && *d.Min != math.MinInt64:
		return d.Min
	default:
		return nil
	}
}

// effectiveMax is the highest value, which the engine's own highest states as 2^63-1 or as leaving it out.
func (d SequenceDef) effectiveMax() *int64 {
	switch {
	case !d.ascending():
		if d.Max != nil {
			return d.Max
		}

		return Count(-1)
	case d.Max != nil && *d.Max != math.MaxInt64:
		return d.Max
	default:
		return nil
	}
}

// effectiveStart is the first value, which the bound it counts away from decides when none is stated.
func (d SequenceDef) effectiveStart() int64 {
	switch {
	case d.Start != nil:
		return *d.Start
	case d.ascending():
		return *d.effectiveMin()
	default:
		return *d.effectiveMax()
	}
}

// effectiveIncrement is the step between values.
func (d SequenceDef) effectiveIncrement() int64 {
	if d.Increment == nil {
		return 1
	}

	return *d.Increment
}

// effectiveCache is how many values a session reserves at once.
func (d SequenceDef) effectiveCache() int64 {
	if d.Cache == nil {
		return 1
	}

	return *d.Cache
}

// canonical returns the definition with every attribute that states its own default left absent.
func (d SequenceDef) canonical() SequenceDef {
	canonical := SequenceDef{Cycle: d.Cycle}

	if increment := d.effectiveIncrement(); increment != 1 {
		canonical.Increment = Count(increment)
	}

	if d.Min != nil && ((d.ascending() && *d.Min != 1) || (!d.ascending() && *d.Min != math.MinInt64)) {
		canonical.Min = Count(*d.Min)
	}

	if d.Max != nil && ((d.ascending() && *d.Max != math.MaxInt64) || (!d.ascending() && *d.Max != -1)) {
		canonical.Max = Count(*d.Max)
	}

	if d.Start != nil && *d.Start != canonical.effectiveStart() {
		canonical.Start = Count(*d.Start)
	}

	if cache := d.effectiveCache(); cache != 1 {
		canonical.Cache = Count(cache)
	}

	return canonical
}

// equal reports whether two definitions count the same way, whichever defaults each one spelled out.
func (d SequenceDef) equal(other SequenceDef) bool {
	left, right := d.canonical(), other.canonical()

	return left.Cycle == right.Cycle && sameCount(left.Start, right.Start) &&
		sameCount(left.Increment, right.Increment) && sameCount(left.Min, right.Min) &&
		sameCount(left.Max, right.Max) && sameCount(left.Cache, right.Cache)
}

// sameCount reports whether two optional integers hold the same value, both absent included.
func sameCount(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}

	return *a == *b
}

// check reports a definition no engine can create: no step, no cache, or a start outside its bounds.
func (d SequenceDef) check() error {
	if d.Increment != nil && *d.Increment == 0 {
		return errors.New("increment is 0, which never moves; omit it for 1")
	}

	if d.Cache != nil && *d.Cache < 1 {
		return fmt.Errorf("cache is %d; it reserves at least 1 value, and omitting it means 1", *d.Cache)
	}

	low, high := d.effectiveMin(), d.effectiveMax()

	if low != nil && high != nil && *low >= *high {
		return fmt.Errorf("min %d is not below max %d (a bound left out means 1 for min ascending "+
			"and -1 for max descending)", *low, *high)
	}

	start := d.effectiveStart()

	if low != nil && start < *low {
		return fmt.Errorf("start %d is below min %d", start, *low)
	}

	if high != nil && start > *high {
		return fmt.Errorf("start %d is above max %d", start, *high)
	}

	return nil
}

// Sequence is a change to a stand-alone sequence, built up and then applied in one call.
type Sequence struct {
	build *builder
	name  string
}

// Apply emits everything built against this sequence, and returns the first problem found.
func (q *Sequence) Apply(ctx context.Context) error {
	return q.build.apply(ctx)
}

// Name returns the sequence these changes act on.
func (q *Sequence) Name() string {
	return q.name
}

// Create defines how the sequence counts, an attribute left out taking its neutral default.
func (q *Sequence) Create(def SequenceDef) *Sequence {
	q.build.add(&CreateSequence{Sequence: q.name, SequenceDef: def})

	return q
}

// Alter restates how the sequence counts, leaving the value it has reached where it is, which Was makes reversible.
func (q *Sequence) Alter(def SequenceDef) *SequenceRecord {
	op := &AlterSequence{Sequence: q.name, Set: def}
	q.build.add(op)

	return &SequenceRecord{Sequence: q, record: func(d *SequenceDef) { op.From = d }}
}

// Drop removes the sequence, and with it the value it had reached, which Was makes reversible.
func (q *Sequence) Drop() *SequenceRecord {
	op := &DropSequence{Sequence: q.name}
	q.build.add(op)

	return &SequenceRecord{Sequence: q, record: func(d *SequenceDef) { op.From = d }}
}

// SequenceRecord is a sequence change that may record how the sequence counted before it.
type SequenceRecord struct {
	*Sequence
	record func(*SequenceDef)
}

// Was records how the sequence counted before this change; without it the change cannot be undone.
func (r *SequenceRecord) Was(prior SequenceDef) *Sequence {
	r.record(&prior)

	return r.Sequence
}
