package schema

import (
	"math"
	"strings"
	"testing"
)

func TestASequenceStatingItsDefaultsIsTheSequenceThatLeavesThemOut(t *testing.T) {
	cases := map[string]struct{ stated, bare SequenceDef }{
		"ascending": {
			stated: SequenceDef{Start: new(int64(1)), Increment: new(int64(1)), Min: new(int64(1)),
				Cache: new(int64(1))},
		},
		"descending": {
			stated: SequenceDef{Start: new(int64(-1)), Increment: new(int64(-2)), Max: new(int64(-1))},
			bare:   SequenceDef{Increment: new(int64(-2))},
		},
		"a start at a stated min": {
			stated: SequenceDef{Start: new(int64(50)), Min: new(int64(50))},
			bare:   SequenceDef{Min: new(int64(50))},
		},
		"int64's highest as an ascending max": {
			stated: SequenceDef{Max: new(int64(math.MaxInt64))},
		},
		"int64's lowest as a descending min": {
			stated: SequenceDef{Increment: new(int64(-1)), Min: new(int64(math.MinInt64))},
			bare:   SequenceDef{Increment: new(int64(-1))},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if !tc.stated.Equal(tc.bare) {
				t.Fatalf("%+v and %+v count the same way but compare unequal (canonical %+v and %+v)",
					tc.stated, tc.bare, tc.stated.Canonical(), tc.bare.Canonical())
			}
		})
	}
}

func TestSequencesThatCountDifferentlyCompareUnequal(t *testing.T) {
	base := SequenceDef{Start: new(int64(10))}
	others := map[string]SequenceDef{
		"int64's lowest as an ascending min": {Start: new(int64(10)), Min: new(int64(math.MinInt64))},
		"start":                              {Start: new(int64(11))},
		"increment":                          {Start: new(int64(10)), Increment: new(int64(2))},
		"min":                                {Start: new(int64(10)), Min: new(int64(5))},
		"max":                                {Start: new(int64(10)), Max: new(int64(100))},
		"cache":                              {Start: new(int64(10)), Cache: new(int64(20))},
		"cycle":                              {Start: new(int64(10)), Cycle: true},
	}

	for name, other := range others {
		t.Run(name, func(t *testing.T) {
			if base.Equal(other) {
				t.Fatalf("%+v and %+v differ in %s but compare equal", base, other, name)
			}

			if Render(Snapshot{Sequences: []Sequence{{Name: "s", SequenceDef: base}}}) ==
				Render(Snapshot{Sequences: []Sequence{{Name: "s", SequenceDef: other}}}) {
				t.Fatalf("a round trip comparing renderings cannot see a changed %s", name)
			}
		})
	}
}

func TestASequenceNoEngineCanCreateIsRefusedSayingWhy(t *testing.T) {
	cases := map[string]struct {
		def  SequenceDef
		want string
	}{
		"no step":                   {SequenceDef{Increment: new(int64(0))}, "increment is 0"},
		"no cache":                  {SequenceDef{Cache: new(int64(0))}, "cache is 0"},
		"bounds crossed":            {SequenceDef{Min: new(int64(10)), Max: new(int64(10))}, "not below max"},
		"default min above max":     {SequenceDef{Max: new(int64(0))}, "min 1 is not below max 0"},
		"start below min":           {SequenceDef{Start: new(int64(0))}, "start 0 is below min 1"},
		"start above max":           {SequenceDef{Start: new(int64(9)), Max: new(int64(5))}, "above max 5"},
		"descending start above -1": {SequenceDef{Increment: new(int64(-1)), Start: new(int64(0))}, "above max -1"},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := tc.def.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate() = %v, want an error naming %q", err, tc.want)
			}
		})
	}
}

func TestASequenceSharesTheNamespaceItsTablesAndViewsLiveIn(t *testing.T) {
	claims := map[string]struct {
		held Snapshot
		want string
	}{
		"a table": {Snapshot{Tables: []Table{{Name: "orders"}}, Sequences: []Sequence{{Name: "orders"}}},
			"a sequence and a table"},
		"another sequence": {Snapshot{Sequences: []Sequence{{Name: "orders"}, {Name: "orders"}}},
			"a sequence and a sequence"},
	}

	for name, claim := range claims {
		t.Run(name, func(t *testing.T) {
			if err := claim.held.Validate(); err == nil || !strings.Contains(err.Error(), claim.want) {
				t.Fatalf("Validate() = %v, want the two claims on one name refused", err)
			}
		})
	}
}
