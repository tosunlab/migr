package migr

import (
	"errors"
	"strings"
	"testing"
)

// squashed is a hand-written migration declaring the versions it folded in.
type squashed struct {
	plain
	// folded is what it declares it replaces.
	folded []string
}

// Replaces returns the declared versions.
func (m squashed) Replaces() []string { return m.folded }

func TestDiscoverReportsAMigrationDeclaringReplacements(t *testing.T) {
	got, _ := discovered(t, squashed{folded: []string{"20260101T000000", "20260102T000000"}})

	if len(got.Replaces) != 2 || got.Replaces[0] != "20260101T000000" ||
		got.Replaces[1] != "20260102T000000" {
		t.Errorf("discover reported replaces as %v", got.Replaces)
	}
}

func TestAMigrationDeclaringNoReplacementsSendsNoReplaces(t *testing.T) {
	if _, raw := discovered(t, plain{}); strings.Contains(raw, `"replaces"`) {
		t.Errorf("discover rendered %s for a migration declaring no replacements", raw)
	}
}

func TestAnEmptyReplacesListSendsNoReplaces(t *testing.T) {
	if _, raw := discovered(t, squashed{folded: []string{}}); strings.Contains(raw, `"replaces"`) {
		t.Errorf("discover rendered %s for an empty replaces list", raw)
	}
}

func TestAMalformedReplacementIsARegistrationError(t *testing.T) {
	_, err := accept(squashed{folded: []string{"not-a-version"}}, file)
	if !errors.Is(err, ErrInvalidReplaces) || !strings.Contains(err.Error(), file) {
		t.Errorf("registration returned %v, want ErrInvalidReplaces naming the file", err)
	}
}

func TestADuplicateReplacementIsARegistrationError(t *testing.T) {
	_, err := accept(squashed{folded: []string{"20260101T000000", "20260101T000000"}}, file)
	if !errors.Is(err, ErrInvalidReplaces) {
		t.Errorf("registration returned %v, want ErrInvalidReplaces", err)
	}
}

func TestAReplacementNotOlderThanTheSquashIsARegistrationError(t *testing.T) {
	_, err := accept(squashed{folded: []string{version}}, file)
	if !errors.Is(err, ErrInvalidReplaces) {
		t.Errorf("registration returned %v, want ErrInvalidReplaces", err)
	}
}
