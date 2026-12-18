//go:build windows

package plugin

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/tosunlab/migr/internal/remedy"
)

// exeSuffix is the suffix a runnable stand-in plugin's file name carries, which Windows requires.
const exeSuffix = ".exe"

// On Windows a bare plugin name is searched with a .exe suffix too, since that is what is runnable (bug 7).
func TestDriverCandidatesTriesTheExeSuffix(t *testing.T) {
	got := driverCandidates("migr-driver-x")
	if !slices.Contains(got, "migr-driver-x.exe") {
		t.Errorf("driverCandidates(%q) = %v, want it to include the .exe form", "migr-driver-x", got)
	}
}

// A migr.yaml that names ./bin/migr-driver-x runs unchanged on Windows, where the file is migr-driver-x.exe.
func TestResolvePluginFindsTheExeOfAPathWrittenWithoutOne(t *testing.T) {
	dir := t.TempDir()
	want := executableFile(t, dir, "migr-driver-x")

	got, err := resolvePlugin("./migr-driver-x", dir)
	if err != nil {
		t.Fatalf("resolving a plugin path written without .exe: %v", err)
	}

	if got != want {
		t.Errorf("resolved to %q, want the .exe beside the path as written", got)
	}
}

// An extensionless file is one exec cannot start on Windows, so it is a configuration error naming the fix.
func TestResolvePluginRefusesAFileWindowsCannotRun(t *testing.T) {
	dir := t.TempDir()

	if err := os.WriteFile(filepath.Join(dir, "migr-driver-x"), []byte("MZ"), 0o644); err != nil {
		t.Fatalf("writing a stand-in plugin: %v", err)
	}

	_, err := resolvePlugin("./migr-driver-x", dir)
	if err == nil {
		t.Fatal("an extensionless plugin resolved, though Windows cannot start it")
	}

	if remedy.Of(err) != notExecutableHint {
		t.Errorf("remedy = %q, want %q", remedy.Of(err), notExecutableHint)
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
