package selfexec

import (
	"slices"
	"strings"
	"testing"
)

func TestAChildNeverSleepsBeforeExitingAndKeepsEveryRaceOptionTheParentSet(t *testing.T) {
	t.Setenv("GORACE", "halt_on_error=1 atexit_sleep_ms=250")
	t.Setenv("MIGR_SELFEXEC_KEPT", "yes")

	env := Environ("MIGR_SELFEXEC_ADDED=1")

	var race []string

	for _, kv := range env {
		if strings.HasPrefix(kv, "GORACE=") {
			race = append(race, kv)
		}
	}

	if want := []string{"GORACE=atexit_sleep_ms=0 halt_on_error=1 atexit_sleep_ms=250"}; !slices.Equal(race, want) {
		t.Errorf("the child's GORACE is %q, want %q", race, want)
		t.Log("The parent's own options come last, so one it set on purpose still wins.")
	}

	if !slices.Contains(env, "MIGR_SELFEXEC_KEPT=yes") || env[len(env)-1] != "MIGR_SELFEXEC_ADDED=1" {
		t.Errorf("the child's environment lost the parent's or the extra variables: %q", env)
	}
}

func TestAChildOfAParentWithNoRaceOptionsStillNeverSleeps(t *testing.T) {
	t.Setenv("GORACE", "")

	if env := Environ(); !slices.Contains(env, "GORACE=atexit_sleep_ms=0") {
		t.Errorf("the child's environment carries no exit-sleep override: %q", env)
	}
}
