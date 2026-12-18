package cli

import (
	"errors"
	"slices"
	"testing"

	"github.com/spf13/cobra"
)

func TestAGroupExitsWithTheCodeEveryFailureAgreesOnElseARuntimeFailure(t *testing.T) {
	failing := func(code int) *outcome {
		return &outcome{name: "t", err: NewExitError(code, errors.New("failed"))}
	}

	cases := []struct {
		name     string
		outcomes []*outcome
		want     int
	}{
		{"every database succeeded", []*outcome{{name: "a"}, {name: "b"}}, ExitOK},
		{"every failure is drift", []*outcome{{name: "a"}, failing(ExitDrift), failing(ExitDrift)}, ExitDrift},
		{"every failure waits for a cutover", []*outcome{failing(ExitAwaiting), {name: "b"}}, ExitAwaiting},
		{"the failures disagree", []*outcome{failing(ExitDrift), failing(ExitLock)}, ExitRuntime},
	}

	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			if got := ExitCode(groupFailure(one.outcomes)); got != one.want {
				t.Errorf("a group whose databases exited %v exits %d, want %d", codesOf(one.outcomes), got, one.want)
			}
		})
	}
}

// codesOf lists each outcome's own exit code, for a message.
func codesOf(outcomes []*outcome) []int {
	codes := make([]int, 0, len(outcomes))
	for _, one := range outcomes {
		codes = append(codes, one.code())
	}

	return codes
}

func TestEachDatabaseRunsTheInvocationAsGivenPointedAtItAlone(t *testing.T) {
	opts := &options{}
	root := rootCmd(opts)

	var invoked []string

	root.SetArgs([]string{"retire", "--database", "tenants", "20260101T000000", "-vv", "--json"})

	for _, cmd := range root.Commands() {
		if cmd.Name() == "retire" {
			cmd.RunE = func(cmd *cobra.Command, args []string) error {
				invoked = pointedAt(invocationOf(cmd), args, "tenants/acme")

				return nil
			}
		}
	}

	if err := root.Execute(); err != nil {
		t.Fatalf("running the command: %v", err)
	}

	want := []string{"retire", "--json=true", "--verbose=2", "--database=tenants/acme", "--", "20260101T000000"}
	if !slices.Equal(invoked, want) {
		t.Errorf("one database runs %q, want %q: every flag kept, the group's name replaced", invoked, want)
	}
}

func TestADatabasesOutputIsCollectedAsTheDocumentsItPrinted(t *testing.T) {
	cases := map[string]string{
		"":                       "",
		`{"a":1}` + "\n":         `{"a":1}`,
		`{"a":1}` + "\n[2]\n":    `[{"a":1},[2]]`,
		"not json, an error log": "",
	}

	for printed, want := range cases {
		if got := string(documentsOf([]byte(printed))); got != want {
			t.Errorf("documentsOf(%q) = %q, want %q", printed, got, want)
		}
	}
}
