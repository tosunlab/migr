//go:build integration || conformance

package main

import (
	"os"
	"path/filepath"
	"testing"
)

// writePackage puts the manifest and the linked SDK where an npm install in this project would.
func writePackage(t *testing.T, dir string) {
	t.Helper()

	if err := os.WriteFile(filepath.Join(dir, "package.json"),
		[]byte(`{"name":"e2e","type":"module"}`+"\n"), 0o600); err != nil {
		t.Fatalf("staging package.json: %v", err)
	}

	scope := filepath.Join(dir, "node_modules", "@migr")

	if err := os.MkdirAll(scope, 0o750); err != nil {
		t.Fatalf("staging node_modules: %v", err)
	}

	sdk, err := filepath.Abs(filepath.Join("..", "..", "sdk", "typescript"))
	if err != nil {
		t.Fatalf("resolving the SDK: %v", err)
	}

	if err := os.Symlink(sdk, filepath.Join(scope, "sdk")); err != nil {
		t.Fatalf("linking the SDK: %v", err)
	}
}
