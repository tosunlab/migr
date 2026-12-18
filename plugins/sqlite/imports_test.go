package sqlite

import (
	"go/parser"
	gotoken "go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// This module's production code must depend only on the public SDK: an import of migr's internal tree
// (or anything else in the root module) would defeat the point of shipping the driver as a standalone
// plugin. The root module is a test-only dependency here, for the conformance harness; this guards
// that it stays test-only. The exceptions are the SDK itself and this module's own packages.

// allowedMigrPrefixes are the migr import paths production code in this module may name.
var allowedMigrPrefixes = []string{
	"github.com/tosunlab/migr/sdk/driver/",
	"github.com/tosunlab/migr/plugins/sqlite",
}

func TestProductionCodeImportsOnlyTheSDK(t *testing.T) {
	err := filepath.WalkDir(".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if entry.IsDir() {
			return skipDir(entry.Name())
		}

		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}

		checkImports(t, path)

		return nil
	})
	if err != nil {
		t.Fatalf("walking the module: %v", err)
	}
}

// checkImports fails the test for any root-module import a production file names.
func checkImports(t *testing.T, path string) {
	t.Helper()

	file, err := parser.ParseFile(gotoken.NewFileSet(), path, nil, parser.ImportsOnly)
	if err != nil {
		t.Fatalf("parsing %s: %v", path, err)
	}

	for _, spec := range file.Imports {
		imported, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			t.Fatalf("%s: unquoting import %s: %v", path, spec.Path.Value, err)
		}

		if named := strings.HasPrefix(imported, "github.com/tosunlab/migr/"); named && !allowed(imported) {
			t.Errorf("%s imports %q; production code may depend only on github.com/tosunlab/migr/sdk/driver",
				path, imported)
		}
	}
}

// allowed reports whether a migr import is the public SDK or this module's own package.
func allowed(imported string) bool {
	for _, prefix := range allowedMigrPrefixes {
		if strings.HasPrefix(imported, prefix) {
			return true
		}
	}

	return false
}

// skipDir stops the walk descending into test fixtures and tooling output.
func skipDir(name string) error {
	if name == "testdata" || strings.HasPrefix(name, ".") {
		return fs.SkipDir
	}

	return nil
}
