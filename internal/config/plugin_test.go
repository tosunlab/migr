package config

import (
	"slices"
	"strings"
	"testing"
)

// pluginConfig builds a valid config whose default database is varied per test.
func pluginConfig(db Database) *Config {
	cfg := &Config{
		Version:    Version,
		Migrations: Migrations{Dir: "migrations", Language: LanguageSQL},
		Seeds:      Seeds{Dir: "seeds", Table: "migr_seeds"},
		Schema:     Schema{Dir: "schema"},
		Databases:  map[string]Database{"default": db},
	}

	applyDefaults(cfg)

	return cfg
}

func TestAPluginDriverNeedsAPluginBinary(t *testing.T) {
	err := validate(pluginConfig(Database{Driver: PluginDriver, DSN: "cockroach://x"}), "migr.yaml")
	if err == nil {
		t.Fatal("driver: plugin with no plugin binary must be a validation error")
	}

	if !strings.Contains(err.Error(), "databases.default.plugin") {
		t.Errorf("the error does not name the missing key: %v", err)
	}
}

func TestAPluginDriverWithABinaryValidates(t *testing.T) {
	err := validate(pluginConfig(Database{Driver: PluginDriver, Plugin: "./bin/migr-driver-cockroach",
		PluginArgs: []string{"--verbose"}, DSN: "cockroach://x"}), "migr.yaml")
	if err != nil {
		t.Fatalf("a plugin database with a binary must validate: %v", err)
	}
}

func TestAPluginBinaryOnANonPluginDriverIsRefused(t *testing.T) {
	err := validate(pluginConfig(Database{Driver: "postgres", Plugin: "./bin/x", DSN: "postgres://x"}), "migr.yaml")
	if err == nil {
		t.Fatal("a plugin binary on a non-plugin driver must be a validation error")
	}

	if !strings.Contains(err.Error(), "databases.default.plugin") {
		t.Errorf("the error does not name the stray key: %v", err)
	}
}

func TestPluginArgsOnANonPluginDriverAreRefused(t *testing.T) {
	err := validate(pluginConfig(Database{Driver: "postgres", PluginArgs: []string{"--verbose"}, DSN: "postgres://x"}), "migr.yaml")
	if err == nil {
		t.Fatal("plugin arguments on a non-plugin driver must be a validation error")
	}

	if !strings.Contains(err.Error(), "databases.default.plugin_args") {
		t.Errorf("the error does not name the stray key: %v", err)
	}
}

func TestDriverOptionsCarryThePluginBinaryAndArgs(t *testing.T) {
	cfg := pluginConfig(Database{Driver: PluginDriver, Plugin: "./bin/migr-driver-cockroach",
		PluginArgs: []string{"--verbose", "--trace"}, DSN: "cockroach://x"})

	opts := cfg.DriverOptions(cfg.Databases["default"])

	if opts.Plugin != "./bin/migr-driver-cockroach" {
		t.Errorf("opts.Plugin = %q, want the configured plugin path", opts.Plugin)
	}

	if !slices.Equal(opts.PluginArgs, []string{"--verbose", "--trace"}) {
		t.Errorf("opts.PluginArgs = %v, want the configured arguments", opts.PluginArgs)
	}
}
