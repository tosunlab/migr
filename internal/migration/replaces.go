package migration

import (
	"errors"
	"fmt"
	"maps"
	"slices"
)

// ErrReplaces marks squash declarations that cannot all hold at once.
var ErrReplaces = errors.New("these migrations declare replacements that cannot hold")

// Replacements are the migrations each squash declares it folded in, keyed by the squash's version.
type Replacements map[string][]string

// Replacer returns the squash that folded a version in, and whether any did.
func (r Replacements) Replacer(version string) (string, bool) {
	for _, squash := range slices.Sorted(maps.Keys(r)) {
		if slices.Contains(r[squash], version) {
			return squash, true
		}
	}

	return "", false
}

// Redirect returns declared dependencies with every version a squash folded in named as that squash instead.
func (r Replacements) Redirect(declared Declared) Declared {
	redirected := make(Declared, len(declared))

	for version, deps := range declared {
		named := make([]string, 0, len(deps))

		for _, dep := range deps {
			if squash, folded := r.Replacer(dep); folded {
				dep = squash
			}

			if !slices.Contains(named, dep) {
				named = append(named, dep)
			}
		}

		redirected[version] = named
	}

	return redirected
}

// Check refuses a replacement of a newer version, of one a file still carries, or of one two squashes claim.
func (r Replacements) Check(found []Migration) error {
	byVersion := make(map[string]Migration, len(found))
	for _, m := range found {
		byVersion[m.Version] = m
	}

	claimed := make(map[string]string)

	var problems []error

	for _, squash := range slices.Sorted(maps.Keys(r)) {
		file := byVersion[squash].Filename()

		for _, version := range r[squash] {
			if err := replaceable(file, squash, version, byVersion, claimed); err != nil {
				problems = append(problems, err)
			}

			claimed[version] = squash
		}
	}

	if len(problems) > 0 {
		return fmt.Errorf("%w:\n%w", ErrReplaces, errors.Join(problems...))
	}

	return nil
}

// replaceable refuses one replaced version that is not older, is still a file, or another squash already claims.
func replaceable(file, squash, version string, byVersion map[string]Migration, claimed map[string]string) error {
	if version >= squash {
		return fmt.Errorf("%s: it replaces %s, which is not older than itself, and a squash folds in "+
			"only what ran before it", file, version)
	}

	if still, present := byVersion[version]; present {
		return fmt.Errorf("%s: it replaces %s, which is still here; delete the file the squash folded in",
			file, still.Filename())
	}

	if other, taken := claimed[version]; taken {
		return fmt.Errorf("%s: it replaces %s, which %s replaces as well, and one version is folded into "+
			"one squash", file, version, byVersion[other].Filename())
	}

	return nil
}
