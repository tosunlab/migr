package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const regenerate = "run `make sdk-generate` and commit the result"

// TestGeneratedTreesAreInSync fails when a committed SDK or plugin file differs from a fresh run.
func TestGeneratedTreesAreInSync(t *testing.T) {
	root := repoRoot(t)
	out := t.TempDir()

	if err := run(root, out); err != nil {
		t.Fatalf("regenerating: %v", err)
	}

	for _, spec := range append(append([]pkgSpec{}, sdkPackages...), pluginPackages...) {
		compareDir(t, filepath.Join(root, spec.dst), filepath.Join(out, spec.dst))
	}
}

// compareDir asserts the committed and freshly generated .go files in a package are identical.
func compareDir(t *testing.T, committed, fresh string) {
	t.Helper()

	want := goFiles(t, fresh)
	got := goFiles(t, committed)

	for name, data := range want {
		existing, ok := got[name]
		if !ok {
			t.Errorf("%s is not committed; %s", filepath.Join(committed, name), regenerate)

			continue
		}

		if normalized(existing) != normalized(data) {
			t.Errorf("%s is out of date; %s", filepath.Join(committed, name), regenerate)
		}

		delete(got, name)
	}

	for name := range got {
		t.Errorf("%s is stale (no longer generated); %s", filepath.Join(committed, name), regenerate)
	}
}

// normalized drops carriage returns so a CRLF checkout compares equal to the generator's LF output.
func normalized(data []byte) string {
	return strings.ReplaceAll(string(data), "\r\n", "\n")
}

// goFiles reads every Go source file directly in dir, keyed by base name.
func goFiles(t *testing.T, dir string) map[string][]byte {
	t.Helper()

	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string][]byte{}
		}

		t.Fatalf("reading %s: %v", dir, err)
	}

	files := map[string][]byte{}

	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}

		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatalf("reading %s: %v", filepath.Join(dir, entry.Name()), err)
		}

		files[entry.Name()] = data
	}

	return files
}

// repoRoot returns the repository root, two directories above this test's package.
func repoRoot(t *testing.T) string {
	t.Helper()

	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolving repo root: %v", err)
	}

	return root
}
