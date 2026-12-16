package history

import (
	"slices"
	"testing"
)

// squashOver stages a squash at minute 40 folding in users at 30 and teams at 31, and the files themselves.
func squashOver(t *testing.T) (squash, users, teams File) {
	t.Helper()

	users = file(30, "add_users", "-- users")
	teams = file(31, "add_teams", "-- teams")
	squash = file(40, "squash", "-- squash").Replacing([]string{users.migration.Version, teams.migration.Version})

	return squash, users, teams
}

// only reconciles the squash alone, as the project holds it once the files it folded in are deleted.
func only(t *testing.T, squash File, runs ...Record) []Status {
	t.Helper()

	return reconcile(t, []File{squash}, runs...)
}

func TestASquashOverAFreshDatabaseIsPending(t *testing.T) {
	squash, _, _ := squashOver(t)

	statuses := only(t, squash)
	if len(statuses) != 1 || statuses[0].State != StatePending {
		t.Log("The rows of what it folded in are its own history now, not migrations a file lost.")
		t.Fatalf("a squash over an empty history resolved to %+v, want one pending", statuses)
	}
}

func TestASquashWhoseEveryMemberRanIsAppliedAndTheirRowsAreNotMissing(t *testing.T) {
	squash, users, teams := squashOver(t)

	statuses := only(t, squash, up(users, 1, Applied), up(teams, 2, Applied))
	if len(statuses) != 1 {
		t.Log("The rows of what it folded in are its own history now, not migrations a file lost.")
		t.Fatalf("reconciling produced %+v, want the squash alone", statuses)
	}

	st := statuses[0]
	if st.State != StateApplied || !slices.Equal(st.Through, squash.replaces) || st.Recorded.Batch != 2 {
		t.Errorf("the squash resolved to %+v, want applied through both, anchored on the last run", st)
	}
}

func TestASquashWhoseMembersRanOnlyInPartIsPartial(t *testing.T) {
	squash, users, _ := squashOver(t)

	statuses := only(t, squash, up(users, 1, Applied))
	if len(statuses) != 1 || statuses[0].State != StatePartial ||
		!slices.Equal(statuses[0].Through, []string{users.migration.Version}) {
		t.Log("Pending would let migr up create what the database already holds.")
		t.Fatalf("a squash half of whose members ran resolved to %+v, want partial through users", statuses)
	}
}

func TestASquashOneOfWhoseMembersStoppedPartwayIsPartial(t *testing.T) {
	squash, users, teams := squashOver(t)

	if got := only(t, squash, up(users, 1, Applied), up(teams, 2, Dirty))[0].State; got != StatePartial {
		t.Errorf("a squash with a member left dirty resolved to %s, want %s", got, StatePartial)
	}
}

func TestASquashThatRanItselfIsAnsweredByItsOwnRuns(t *testing.T) {
	squash, users, teams := squashOver(t)

	statuses := only(t, squash, up(users, 1, Applied), up(teams, 2, Applied), down(squash, 3, Applied))
	if len(statuses) != 1 || statuses[0].State != StatePending || len(statuses[0].Through) != 0 {
		t.Log("Its own rollback is the latest thing that happened; the members' rows predate it.")
		t.Fatalf("a squash rolled back after its members ran resolved to %+v, want pending by its own run",
			statuses)
	}

	if got := only(t, squash, up(squash, 1, Applied))[0].State; got != StateApplied {
		t.Errorf("a squash that ran on a fresh database resolved to %s, want %s", got, StateApplied)
	}
}

func TestAnOlderRowNoFileExplainsMakesASquashNoneOfWhoseMembersRanPartial(t *testing.T) {
	squash, users, _ := squashOver(t)
	ancestral := file(10, "earlier", "-- earlier")
	later := squash.Replacing([]string{users.migration.Version})

	statuses := only(t, later, up(ancestral, 1, Applied))
	if len(statuses) != 1 || statuses[0].State != StatePartial {
		t.Log("That row is what an earlier squash's release left on a database that skipped it; pending")
		t.Log("would run this squash over the schema that row built.")
		t.Fatalf("a squash over a database holding an older unexplained row resolved to %+v, want partial",
			statuses)
	}
}

func TestARowNewerThanEverySquashIsStillMissing(t *testing.T) {
	squash, users, teams := squashOver(t)
	newer := file(50, "add_posts", "-- posts")

	statuses := only(t, squash, up(users, 1, Applied), up(teams, 2, Applied), up(newer, 3, Applied))
	if got := versionsOf(statuses); !slices.Equal(got, []string{squash.migration.Version, newer.migration.Version}) ||
		statuses[1].State != StateMissing {
		t.Errorf("reconciling produced %+v, want the squash and the newer version missing", statuses)
	}
}
