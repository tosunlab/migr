package main

import (
	"os"
	"slices"
	"testing"

	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/driver/mysql"
	"github.com/tosunlab/migr/internal/driver/plugin"
	"github.com/tosunlab/migr/internal/driver/postgres"
	"github.com/tosunlab/migr/internal/driver/sqlite"
)

func TestEveryDriverThisBinaryRegistersCanBeBuilt(t *testing.T) {
	registry, err := drivers()
	if err != nil {
		t.Fatalf("drivers: %v", err)
	}

	want := []string{mysql.Name, plugin.Name, postgres.Name, sqlite.Name}
	if got := registry.Names(); !slices.Equal(got, want) {
		t.Fatalf("this binary registers %v, want %v", got, want)
	}

	for _, name := range []string{mysql.Name, postgres.Name, sqlite.Name} {
		built, err := registry.New(name, driver.Options{})
		if err != nil {
			t.Errorf("building %s: %v", name, err)

			continue
		}

		if built.Name() != name {
			t.Errorf("%s reports its name as %q", name, built.Name())
		}
	}

	assertPluginBuilds(t, registry)

	t.Log("This is the only package that may name a concrete driver (invariant #1), so a driver")
	t.Log("whose constructor refuses the options a bare project gives it is unreachable and")
	t.Log("nothing else would say so. The plugin driver needs a plugin binary, so it is built")
	t.Log("against one and reports the registered name until it starts rather than a bare build.")
}

// assertPluginBuilds checks the plugin driver builds against a plugin path and refuses a missing one.
func assertPluginBuilds(t *testing.T, registry *driver.Registry) {
	t.Helper()

	self, err := os.Executable()
	if err != nil {
		t.Fatalf("locating an executable to stand in for a plugin: %v", err)
	}

	built, err := registry.New(plugin.Name, driver.Options{Plugin: self})
	if err != nil {
		t.Fatalf("building %s against a plugin binary: %v", plugin.Name, err)
	}

	if built.Name() != plugin.Name {
		t.Errorf("%s reports its name as %q before it starts", plugin.Name, built.Name())
	}

	if _, err := registry.New(plugin.Name, driver.Options{}); err == nil {
		t.Errorf("%s was built with no plugin configured, which is a configuration error", plugin.Name)
	}
}
