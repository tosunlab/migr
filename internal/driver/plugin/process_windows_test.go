//go:build windows

package plugin

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// On Windows a bare plugin name is searched with a .exe suffix too, since that is what is runnable (bug 7).
func TestDriverCandidatesTriesTheExeSuffix(t *testing.T) {
	got := driverCandidates("migr-driver-x")
	if !slices.Contains(got, "migr-driver-x.exe") {
		t.Errorf("driverCandidates(%q) = %v, want it to include the .exe form", "migr-driver-x", got)
	}
}

// On Windows a regular file needs no execute bit to be a valid plugin, so a bare name resolves (bug 7).
func TestResolvePluginSearchesTheDriverPathForAnExe(t *testing.T) {
	dir := t.TempDir()

	path := filepath.Join(dir, "migr-driver-bare.exe")
	if err := os.WriteFile(path, []byte("MZ"), 0o644); err != nil {
		t.Fatalf("writing a stand-in plugin: %v", err)
	}

	t.Setenv(driverPathVar, dir)

	got, err := resolvePlugin("migr-driver-bare", "")
	if err != nil {
		t.Fatalf("resolving a bare plugin name to its .exe: %v", err)
	}

	if filepath.Base(got) != "migr-driver-bare.exe" {
		t.Errorf("resolved to %q, want the .exe on the driver search path", got)
	}
}
