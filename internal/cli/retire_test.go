package cli

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRetireListsTheOriginalACutoverKeptWithItsSizeAndAge(t *testing.T) {
	dir, _, drivers := stagedRetired(t)

	stdout, _, err := at(t, dir, drivers, noon.Add(3*time.Hour), "retire")
	if err != nil {
		t.Fatalf("retire: %v", err)
	}

	for _, want := range []string{"1 original(s) kept by a shadow-table cutover", "users kept as " + usersRetired,
		"10.0 MB", "cut over 3h0m0s ago", "next: migr retire VERSION drops one"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("the listing does not say %q:\n%s", want, stdout)
		}
	}

	stdout, _, err = at(t, dir, drivers, noon.Add(3*time.Hour), "--json", "retire")
	if err != nil {
		t.Fatalf("retire --json: %v", err)
	}

	var report retireReport
	if err := json.Unmarshal([]byte(stdout), &report); err != nil {
		t.Fatalf("decoding %s: %v", stdout, err)
	}

	if len(report.Retired) != 1 || report.Retired[0].Bytes == nil || *report.Retired[0].Bytes != 10<<20 ||
		!report.Retired[0].CutOverAt.Equal(noon) || report.Retired[0].Retired != usersRetired {
		t.Errorf("--json reports %s", stdout)
	}
}

func TestRetireDropsTheOriginalRunningTheDriversStatementAndForgetsItsState(t *testing.T) {
	dir, f, drivers := stagedRetired(t)

	stdout, _, err := at(t, dir, drivers, noon, "retire", versionAt(0))
	if err != nil {
		t.Fatalf("retire %s: %v", versionAt(0), err)
	}

	if !slices.Contains(f.statements, "-- drop "+usersRetired) {
		t.Errorf("the drop ran %v, not the driver's statement for %s", f.statements, usersRetired)
	}

	if _, kept := f.states[versionAt(0)]; kept {
		t.Error("the shadow-table state outlived the retirement")
	}

	for _, want := range []string{"dropped " + usersRetired + ", the original of users", "(10.0 MB)",
		"no original is kept by a shadow-table cutover"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("the retirement does not say %q:\n%s", want, stdout)
		}
	}

	if !f.asked("lock") {
		t.Errorf("the drop ran without the migration lock: %v", f.calls)
	}
}

func TestRetireDryRunPrintsTheDropAndRunsNothing(t *testing.T) {
	dir, f, drivers := stagedRetired(t)
	before := len(f.statements)

	stdout, _, err := at(t, dir, drivers, noon, "retire", versionAt(0), "--dry-run")
	if err != nil {
		t.Fatalf("retire --dry-run: %v", err)
	}

	if ran := f.statements[before:]; len(ran) != 0 {
		t.Errorf("a dry run executed %v", ran)
	}

	if _, kept := f.states[versionAt(0)]; !kept {
		t.Error("a dry run cleared the shadow-table state")
	}

	for _, want := range []string{"would drop " + usersRetired, "  -- drop " + usersRetired, "nothing ran: --dry-run",
		"1 original(s) kept"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("the dry run does not say %q:\n%s", want, stdout)
		}
	}
}

func TestAnOriginalAlreadyDroppedByHandIsSaidToBeGoneAndRetiringItClearsItsState(t *testing.T) {
	dir, f, drivers := stagedRetired(t)
	f.sizes = map[string]int64{}

	stdout, _, err := at(t, dir, drivers, noon, "retire")
	if err != nil || !strings.Contains(stdout, "already dropped (retiring it clears its state)") {
		t.Fatalf("the listing of a gone original says (%v):\n%s", err, stdout)
	}

	if _, _, err := at(t, dir, drivers, noon, "retire", versionAt(0)); err != nil {
		t.Fatalf("retiring a gone original: %v", err)
	}

	if _, kept := f.states[versionAt(0)]; kept {
		t.Error("retiring a gone original left its state behind")
		t.Log("The driver's drop is IF EXISTS, so an original dropped by hand still retires cleanly,")
		t.Log("and the state is what would otherwise list it forever.")
	}
}
