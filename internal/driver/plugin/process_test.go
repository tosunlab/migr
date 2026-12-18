package plugin

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/tosunlab/migr/internal/remedy"
)

// executableFile writes an executable file in dir and returns its path.
func executableFile(t *testing.T, dir, name string) string {
	t.Helper()

	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("writing a stand-in plugin: %v", err)
	}

	return path
}

func TestResolvePluginReportsAMissingSettingWithARemedy(t *testing.T) {
	_, err := resolvePlugin("", "")
	if !errors.Is(err, errNoPlugin) {
		t.Fatalf("resolvePlugin(\"\") = %v, want errNoPlugin", err)
	}

	if remedy.Of(err) == "" {
		t.Errorf("the config error carries no remedy: %v", err)
	}
}

func TestResolvePluginRefusesAMissingPath(t *testing.T) {
	dir := t.TempDir()

	if _, err := resolvePlugin(filepath.Join(dir, "missing"), ""); err == nil {
		t.Error("a missing plugin path must be a configuration error")
	}
}

// Bug 11: a resolved plugin path is absolute, so the file validated is the file executed under cmd.Dir.
func TestResolvePluginMakesARelativeResultAbsolute(t *testing.T) {
	dir := t.TempDir()
	rel := filepath.Base(dir)
	t.Chdir(filepath.Dir(dir))

	if err := os.WriteFile(filepath.Join(rel, "migr-driver-x"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("writing a stand-in plugin: %v", err)
	}

	got, err := resolvePlugin("./migr-driver-x", rel)
	if err != nil {
		t.Fatalf("resolving a relative plugin path: %v", err)
	}

	if !filepath.IsAbs(got) {
		t.Errorf("resolvePlugin returned a relative path %q; the file validated would differ from the one run", got)
	}
}

func TestResolvePluginAnchorsARelativePathAgainstTheProjectDir(t *testing.T) {
	dir := t.TempDir()
	executableFile(t, dir, "migr-driver-x")

	got, err := resolvePlugin("./migr-driver-x", dir)
	if err != nil {
		t.Fatalf("resolving a relative plugin path: %v", err)
	}

	if got != filepath.Join(dir, "migr-driver-x") {
		t.Errorf("resolved to %q, want the path under the project dir", got)
	}
}

func TestResolvePluginSearchesTheDriverPathForABareName(t *testing.T) {
	dir := t.TempDir()
	executableFile(t, dir, "migr-driver-bare")
	t.Setenv(driverPathVar, dir)

	got, err := resolvePlugin("migr-driver-bare", "")
	if err != nil {
		t.Fatalf("resolving a bare plugin name on %s: %v", driverPathVar, err)
	}

	if got != filepath.Join(dir, "migr-driver-bare") {
		t.Errorf("resolved to %q, want the path found on the driver search path", got)
	}
}
