package schema

import (
	"errors"
	"fmt"
	"math"
	"strings"
)

// Sequence is one stand-alone sequence: a named counter the namespace holds beside its tables.
type Sequence struct {
	// Name is the sequence's own name, unqualified.
	Name string `json:"name"`
	SequenceDef
	// Beyond marks a sequence the operation set cannot express -- one of a type narrower than int64, for instance.
	Beyond *Unrepresented `json:"beyond,omitempty"`
}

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

// Ascending reports whether the sequence counts up, which decides what an absent bound means.
func (d SequenceDef) Ascending() bool {
	return d.Increment == nil || *d.Increment > 0
}

// EffectiveMin is the lowest value, absent only for a descending sequence at the engine's lowest, which int64's lowest also states.
func (d SequenceDef) EffectiveMin() *int64 {
	switch {
	case d.Min == nil && d.Ascending():
		return new(int64(1))
	case d.Min == nil, !d.Ascending() && *d.Min == math.MinInt64:
		return nil
	default:
		return new(*d.Min)
	}
}

// EffectiveMax is the highest value, absent only for an ascending sequence at the engine's highest, which int64's highest also states.
func (d SequenceDef) EffectiveMax() *int64 {
	switch {
	case d.Max == nil && !d.Ascending():
		return new(int64(-1))
	case d.Max == nil, d.Ascending() && *d.Max == math.MaxInt64:
		return nil
	default:
		return new(*d.Max)
	}
}

// EffectiveStart is the first value, which the bound it counts away from decides when none is stated.
func (d SequenceDef) EffectiveStart() int64 {
	switch {
	case d.Start != nil:
		return *d.Start
	case d.Ascending():
		return *d.EffectiveMin()
	default:
		return *d.EffectiveMax()
	}
}

// EffectiveIncrement is the step between values.
func (d SequenceDef) EffectiveIncrement() int64 {
	if d.Increment == nil {
		return 1
	}

	return *d.Increment
}

// EffectiveCache is how many values a session reserves at once.
func (d SequenceDef) EffectiveCache() int64 {
	if d.Cache == nil {
		return 1
	}

	return *d.Cache
}

// Canonical returns the definition with every attribute that states its own default left absent.
func (d SequenceDef) Canonical() SequenceDef {
	canonical := SequenceDef{Cycle: d.Cycle}

	if increment := d.EffectiveIncrement(); increment != 1 {
		canonical.Increment = &increment
	}

	if low := d.EffectiveMin(); low != nil && (!d.Ascending() || *low != 1) {
		canonical.Min = low
	}

	if high := d.EffectiveMax(); high != nil && (d.Ascending() || *high != -1) {
		canonical.Max = high
	}

	if d.Start != nil && *d.Start != canonical.EffectiveStart() {
		canonical.Start = new(*d.Start)
	}

	if cache := d.EffectiveCache(); cache != 1 {
		canonical.Cache = &cache
	}

	return canonical
}

// Equal reports whether two definitions count the same way, whichever defaults each one spelled out.
func (d SequenceDef) Equal(other SequenceDef) bool {
	left, right := d.Canonical(), other.Canonical()

	return left.Cycle == right.Cycle && sameInt(left.Start, right.Start) &&
		sameInt(left.Increment, right.Increment) && sameInt(left.Min, right.Min) &&
		sameInt(left.Max, right.Max) && sameInt(left.Cache, right.Cache)
}

// sameInt reports whether two optional integers hold the same value, both absent included.
func sameInt(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}

	return *a == *b
}

// Validate reports a definition no engine can create: no step, no cache, or a start outside its bounds.
func (d SequenceDef) Validate() error {
	if d.Increment != nil && *d.Increment == 0 {
		return errors.New("increment is 0, which never moves; omit it for 1")
	}

	if d.Cache != nil && *d.Cache < 1 {
		return fmt.Errorf("cache is %d; it reserves at least 1 value, and omitting it means 1", *d.Cache)
	}

	low, high := d.EffectiveMin(), d.EffectiveMax()

	if low != nil && high != nil && *low >= *high {
		return fmt.Errorf("min %d is not below max %d (a bound left out means 1 for min ascending "+
			"and -1 for max descending)", *low, *high)
	}

	start := d.EffectiveStart()

	if low != nil && start < *low {
		return fmt.Errorf("start %d is below min %d", start, *low)
	}

	if high != nil && start > *high {
		return fmt.Errorf("start %d is above max %d", start, *high)
	}

	return nil
}

// Validate reports whether the sequence names itself and counts in a way an engine can.
func (s Sequence) Validate() error {
	if strings.TrimSpace(s.Name) == "" {
		return errors.New("a sequence has no name")
	}

	if err := s.SequenceDef.Validate(); err != nil {
		return fmt.Errorf("sequence %q: %w", s.Name, err)
	}

	return s.Beyond.Validate()
}

// Equal reports whether two sequences are the same sequence, counting the same way.
func (s Sequence) Equal(other Sequence) bool {
	return s.Name == other.Name && s.SequenceDef.Equal(other.SequenceDef) && s.Beyond.Equal(other.Beyond)
}

// Sequence returns the sequence of the given name, and whether the namespace holds one.
func (s Snapshot) Sequence(name string) (Sequence, bool) {
	for _, sequence := range s.Sequences {
		if sequence.Name == name {
			return sequence, true
		}
	}

	return Sequence{}, false
}
