package migr

import (
	"fmt"
	"time"
)

// Replacer is a squash: a migration that folded older migrations in and declares their versions.
type Replacer interface {
	// Replaces returns the versions this migration folded in, which history reconciles against.
	Replaces() []string
}

// replacesOf returns the versions a migration declares it folded in, and whether it declares any.
func replacesOf(m Migration) ([]string, bool) {
	replacer, ok := m.(Replacer)
	if !ok {
		return nil, false
	}

	return replacer.Replaces(), true
}

// checkReplaces refuses a squash declaration that is not well-formed, duplicated, or not older than itself.
func checkReplaces(m Migration, parsed named) error {
	declared, declares := replacesOf(m)
	if !declares {
		return nil
	}

	seen := make(map[string]struct{}, len(declared))
	for _, version := range declared {
		if _, err := time.Parse(versionLayout, version); err != nil {
			return fmt.Errorf("%w: %s declares a replacement %q that is not a %s UTC timestamp",
				ErrInvalidReplaces, parsed.file, version, versionShape)
		}

		if _, repeated := seen[version]; repeated {
			return fmt.Errorf("%w: %s declares the replacement %q twice", ErrInvalidReplaces,
				parsed.file, version)
		}

		seen[version] = struct{}{}

		if version >= parsed.version {
			return fmt.Errorf("%w: %s declares a replacement %q that is not older than it",
				ErrInvalidReplaces, parsed.file, version)
		}
	}

	return nil
}

// wireReplaces renders the versions a migration declares it folded in, and nothing where it declares none.
func wireReplaces(m Migration) []string {
	declared, declares := replacesOf(m)
	if !declares || len(declared) == 0 {
		return nil
	}

	return declared
}
