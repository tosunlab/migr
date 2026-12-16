package migration

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// squashAt is the squash every case here declares replacements for.
const squashAt = "20260727T160000"

// project parses the filenames given, which is the directory a declaration is checked against.
func project(t *testing.T, filenames ...string) []Migration {
	t.Helper()

	found := make([]Migration, 0, len(filenames))

	for _, name := range filenames {
		m, err := Parse(name)
		if err != nil {
			t.Fatalf("parsing %s: %v", name, err)
		}

		found = append(found, m)
	}

	return found
}

func TestAReplacementOfOlderVersionsNoFileCarriesHolds(t *testing.T) {
	found := project(t, squashAt+"_squash.go", "20260727T170000_later.go")
	r := Replacements{squashAt: {"20260727T150000", "20260727T150100"}}

	if err := r.Check(found); err != nil {
		t.Fatalf("Check: %v", err)
	}
}

func TestAReplacementThatCannotHoldIsRefusedNamingWhy(t *testing.T) {
	cases := map[string]struct {
		found []string
		r     Replacements
		want  string
	}{
		"a version not older than the squash": {
			found: []string{squashAt + "_squash.go"},
			r:     Replacements{squashAt: {"20260727T170000"}},
			want:  "not older than itself",
		},
		"a version a file still carries": {
			found: []string{"20260727T150000_first.go", squashAt + "_squash.go"},
			r:     Replacements{squashAt: {"20260727T150000"}},
			want:  "still here",
		},
		"a version two squashes claim": {
			found: []string{squashAt + "_squash.go", "20260727T170000_again.go"},
			r:     Replacements{squashAt: {"20260727T150000"}, "20260727T170000": {"20260727T150000"}},
			want:  "replaces as well",
		},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			err := c.r.Check(project(t, c.found...))
			if !errors.Is(err, ErrReplaces) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("Check returned %v, want ErrReplaces saying %q", err, c.want)
			}
		})
	}
}

func TestADependencyOnAFoldedInVersionNamesTheSquash(t *testing.T) {
	r := Replacements{squashAt: {"20260727T150000", "20260727T150100"}}
	declared := Declared{"20260727T170000": {"20260727T150000", "20260727T150100", "20260727T165000"}}

	got := r.Redirect(declared)["20260727T170000"]
	if want := []string{squashAt, "20260727T165000"}; !slices.Equal(got, want) {
		t.Errorf("Redirect gave %v, want %v", got, want)
		t.Log("A migration written before the squash still names what it followed; that is the squash now.")
	}
}
