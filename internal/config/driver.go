package config

import (
	"errors"
	"fmt"
	"slices"

	"github.com/tosunlab/migr/internal/driver"
)

// DefaultDatabase is the database a command acts on when --database names none and it exists.
const DefaultDatabase = "default"

// ErrNoDatabase marks a --database naming nothing this config defines, for errors.Is.
var ErrNoDatabase = errors.New("no database by that name is configured")

// ErrAmbiguousDatabase marks a config with several databases and nothing saying which, for errors.Is.
var ErrAmbiguousDatabase = errors.New("this config defines more than one database")

// Target resolves the one database a command acts on: the one named, a tenant, the default, or the only one.
func (c *Config) Target(name string) (string, Database, error) {
	targets, err := c.Targets(name)
	if err != nil {
		return "", Database{}, err
	}

	if len(targets) != 1 {
		names := make([]string, 0, len(targets))
		for _, target := range targets {
			names = append(names, target.Name)
		}

		named := "--database " + name
		if name == "" {
			named = "the database migr.yaml defaults to"
		}

		return "", Database{}, fmt.Errorf("%s %w (%s), and this command acts on one", named, ErrGroup,
			join(names))
	}

	return targets[0].Name, targets[0].Database, nil
}

// ambiguous refuses to guess, since a migr.yaml holding a development and a production target is one file.
func (c *Config) ambiguous() (err error) {
	if len(c.Databases) == 0 {
		return fmt.Errorf("%w: this migr.yaml defines none", ErrNoDatabase)
	}

	return fmt.Errorf("%w and names no %q, so pass --database to say which one: %s",
		ErrAmbiguousDatabase, DefaultDatabase, join(sortedKeys(c.Databases)))
}

// DriverOptions returns what a driver for one database is built from, resolved out of migr.yaml.
func (c *Config) DriverOptions(db Database) driver.Options {
	return driver.Options{
		Schema:            db.Schema,
		HistoryTable:      c.History.Table,
		SeedTable:         c.Seeds.Table,
		LockStrategy:      string(c.Lock.Strategy),
		LockWait:          c.Lock.Timeout.Duration(),
		StatementLockWait: c.Safety.LockTimeout.Duration(),
		Replicas:          revealed(db.Replicas),
		Plugin:            db.Plugin,
		PluginArgs:        db.PluginArgs,
	}
}

// revealed returns every replica's connection string unredacted, for handing to a driver.
func revealed(replicas []Secret) []string {
	if len(replicas) == 0 {
		return nil
	}

	out := make([]string, 0, len(replicas))
	for _, r := range replicas {
		out = append(out, r.Reveal())
	}

	return out
}

// Environments returns every environment a seeds subdirectory may be for, sorted and once each.
func (c *Config) Environments() []string {
	if len(c.Seeds.Environments) > 0 {
		named := slices.Clone(c.Seeds.Environments)
		slices.Sort(named)

		return slices.Compact(named)
	}

	targets := c.Expanded()
	named := make([]string, 0, len(targets))

	for _, target := range targets {
		named = append(named, target.Database.Environment)
	}

	slices.Sort(named)

	return slices.Compact(named)
}
