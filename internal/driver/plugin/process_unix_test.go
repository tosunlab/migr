//go:build unix

package plugin

import (
	"os"
	"path/filepath"
	"testing"
)

// exeSuffix is the suffix a runnable stand-in plugin's file name carries, which Unix does not need.
const exeSuffix = ""

// On Unix a plugin without an execute bit is a configuration error; Windows has no such bit (bug 7).
func TestResolvePluginRefusesANonExecutableFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "plain.txt")

	if err := os.WriteFile(path, []byte("not a program"), 0o644); err != nil {
		t.Fatalf("writing a non-executable file: %v", err)
	}

	if _, err := resolvePlugin(path, ""); err == nil {
		t.Error("a non-executable plugin path must be a configuration error on Unix")
	}
}
