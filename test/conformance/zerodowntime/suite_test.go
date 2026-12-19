package zerodowntime

import (
	"strings"
	"testing"
	"time"

	"github.com/tosunlab/migr/internal/capability"
	"github.com/tosunlab/migr/internal/ir"
)

func TestAPromiseOfNoWaitFailsPastTheBudgetAndAnHonestWorstNeverFails(t *testing.T) {
	budget := 500 * time.Millisecond

	for name, tc := range map[string]struct {
		declared capability.LockImpact
		worst    time.Duration
		fails    bool
		notes    string
	}{
		"free and quiet":         {capability.LockFree, 40 * time.Millisecond, false, "kept"},
		"free and blocking":      {capability.LockFree, 2 * time.Second, true, ""},
		"brief and blocking":     {capability.BriefExclusive, 600 * time.Millisecond, true, ""},
		"brief at the budget":    {capability.BriefExclusive, budget, false, "kept"},
		"rewrite and blocking":   {capability.TableRewrite, 9 * time.Second, false, "honest"},
		"long and blocking":      {capability.LongExclusive, 3 * time.Second, false, "honest"},
		"unknown and blocking":   {capability.LockUnknown, 3 * time.Second, false, "honest"},
		"rewrite that was quiet": {capability.TableRewrite, 10 * time.Millisecond, false, "over-report"},
	} {
		t.Run(name, func(t *testing.T) {
			v := judge(measured{Case: "c", Direction: ir.Up, Declared: tc.declared, Worst: tc.worst,
				Query: "a read", Queries: 10, Held: held{waited: tc.worst, query: "a read"}}, budget)

			if (v.Failed != "") != tc.fails {
				t.Errorf("declared %s and waited %s judged %+v, want failed %v", tc.declared, tc.worst, v, tc.fails)
			}

			if tc.fails && !strings.Contains(v.Failed, "a read") {
				t.Errorf("the failure %q does not name the query that waited", v.Failed)
			}

			if !strings.Contains(v.Note, tc.notes) {
				t.Errorf("the note %q does not say %q", v.Note, tc.notes)
			}
		})
	}

	if v := judge(measured{Declared: ""}, budget); v.Failed != "" || !strings.Contains(v.Note, "no operation") {
		t.Errorf("a direction that runs nothing judged %+v, want a note saying so", v)
	}

	if v := judge(measured{Declared: capability.LockFree}, budget); v.Failed == "" {
		t.Error("a direction no client query overlapped passed, having measured nothing")
	}
}

func TestAPromiseOfNoWaitIsHeldToTheWaitNoConcurrentStallExplains(t *testing.T) {
	budget := 1500 * time.Millisecond
	ms := time.Millisecond

	stalled := attribute([]sample{{start: 0, end: 4200 * ms, query: "a write of zd_s by key 18880"}},
		[]sample{{start: 10 * ms, end: 3900 * ms, query: "a witness read"}})
	if v := judge(measured{Case: "data_backfill", Direction: ir.Up, Declared: capability.BriefExclusive,
		Worst: 4200 * ms, Query: "a write", Queries: 10, Held: stalled}, budget); v.Failed != "" {
		t.Errorf("a 4.2s wait a witness stalled 3.89s of judged %q, want it kept", v.Failed)
	}

	blocked := attribute([]sample{{start: 0, end: 4200 * ms, query: "a write of zd_s by key 18880"}},
		[]sample{{start: 10 * ms, end: 15 * ms}, {start: 2000 * ms, end: 2004 * ms}})
	v := judge(measured{Case: "data_backfill", Direction: ir.Up, Declared: capability.BriefExclusive,
		Worst: 4200 * ms, Query: "a write", Queries: 10, Held: blocked}, budget)

	for _, says := range []string{"waited 4.2s", "4.195s past", "(5ms)", "key 18880"} {
		if !strings.Contains(v.Failed, says) {
			t.Errorf("a 4.2s wait no witness stalled with judged %q, want a failure saying %q", v.Failed, says)
		}
	}
}

func TestAStallExplainsOnlyTheWaitItOverlaps(t *testing.T) {
	ms := time.Millisecond

	for name, tc := range map[string]struct {
		witnesses []sample
		stall     time.Duration
	}{
		"no witness at all":            {nil, 0},
		"a stall before the query":     {[]sample{{start: 0, end: 900 * ms}}, 0},
		"a stall after it":             {[]sample{{start: 2100 * ms, end: 5000 * ms}}, 0},
		"a stall it began inside":      {[]sample{{start: 500 * ms, end: 1500 * ms}}, 500 * ms},
		"a stall that began before it": {[]sample{{start: 0, end: 1600 * ms}}, 600 * ms},
		"the longest of several":       {[]sample{{start: 1100 * ms, end: 1300 * ms}, {start: 1200 * ms, end: 1900 * ms}}, 700 * ms},
	} {
		t.Run(name, func(t *testing.T) {
			got := attribute([]sample{{start: 1000 * ms, end: 2000 * ms, query: "q"}}, tc.witnesses)
			if got.stall != tc.stall || got.unexplained() != time.Second-tc.stall {
				t.Errorf("a 1s query beside %v held %+v, want a stall of %s", tc.witnesses, got, tc.stall)
			}
		})
	}
}

func TestTheQueryHeldToThePromiseIsTheOneAStallExplainsLeast(t *testing.T) {
	ms := time.Millisecond
	clients := []sample{
		{start: 0, end: 3000 * ms, query: "the longest, inside a stall"},
		{start: 4000 * ms, end: 5000 * ms, query: "shorter, with no stall"},
	}

	got := attribute(clients, []sample{{start: 0, end: 2900 * ms}, {start: 4000 * ms, end: 4002 * ms}})
	if got.query != "shorter, with no stall" || got.unexplained() != 998*ms {
		t.Errorf("held %+v, want the 1s query no stall explains", got)
	}
}

func TestTheWorstOfADirectionIsItsCostliestStep(t *testing.T) {
	got := worse(worse(worse("", capability.LockFree), capability.TableRewrite), capability.BriefExclusive)
	if got != capability.TableRewrite {
		t.Errorf("free, rewrite and brief together cost %s, want table_rewrite", got)
	}
}

func TestAQueryStillInFlightCountsForAsLongAsItHasWaited(t *testing.T) {
	done := []sample{
		{start: 0, end: 10 * time.Millisecond, query: "before the window"},
		{start: 95 * time.Millisecond, end: 120 * time.Millisecond, query: "inside"},
		{start: 90 * time.Millisecond, end: 400 * time.Millisecond, query: "straddling"},
	}
	flying := map[int]sample{0: {start: 150 * time.Millisecond, query: "never answered"}}

	worst, which, count := worstOf(done, flying, 100*time.Millisecond, 200*time.Millisecond, 2*time.Second)
	if which != "never answered" || worst != 1850*time.Millisecond || count != 3 {
		t.Errorf("the worst is %s (%s) of %d, want the unanswered query's 1.85s of 3", worst, which, count)
		t.Log("A query blocked until the operation ends would otherwise not be counted at all.")
	}
}

func TestTheBudgetIsTheDefaultOrAValidOverride(t *testing.T) {
	if got, err := budgetFrom(""); err != nil || got != DefaultBudget {
		t.Errorf("an unset budget is %s (%v), want %s", got, err, DefaultBudget)
	}

	if got, err := budgetFrom("2s"); err != nil || got != 2*time.Second {
		t.Errorf("2s read as %s (%v)", got, err)
	}

	for _, bad := range []string{"two seconds", "0s", "-1s"} {
		if _, err := budgetFrom(bad); err == nil {
			t.Errorf("%q was accepted as a budget", bad)
		}
	}
}

func TestEveryKindIsReachedByACaseGoingUpOrComingDown(t *testing.T) {
	ty, err := readTypes()
	if err != nil {
		t.Fatal(err)
	}

	n := names{main: "m", side: "s", other: "o"}
	reached := map[ir.Kind]bool{}

	for _, sc := range scenarios() {
		for _, op := range sc.change(n, ty, fakeLoad{}, "fake") {
			reached[op.Kind()] = true

			if sc.authored {
				continue
			}

			reverse, err := op.Reverse()
			if err != nil {
				t.Errorf("%s's change has no derived down: %v", sc.name, err)

				continue
			}

			reached[reverse.Kind()] = true
		}
	}

	if missing := unreached(reached); len(missing) > 0 {
		t.Errorf("no case reaches %v, so a driver's verdict on it would never be held", missing)
	}
}

func TestAShadowOnlyServerRunsTheShadowCasesAndNothingElse(t *testing.T) {
	shadowed := Suite{ShadowOnly: true}.cases()
	if len(shadowed) == 0 {
		t.Fatal("a shadow-only server runs no case at all")
	}

	for _, sc := range shadowed {
		if !sc.online {
			t.Errorf("a shadow-only server runs %q, which its sibling server already holds", sc.name)
		}
	}

	if all := (Suite{}).cases(); len(all) != len(scenarios()) {
		t.Errorf("a full server runs %d of %d cases", len(all), len(scenarios()))
	}

	if (Suite{ShadowOnly: true}).seeded() != SideRows || (Suite{}).seeded() != SeededRows {
		t.Error("a shadow-only server seeds the million rows only the other cases read")
	}
}
