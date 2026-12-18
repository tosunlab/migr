package config

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Placeholder is how a templated database's dsn, schema, environment and replicas spell the tenant each target is for.
const Placeholder = "{tenant}"

// AllDatabases is the --database value naming every target migr.yaml defines, each tenant of a templated one included.
const AllDatabases = "all"

// tenantSeparator joins a templated database's key and one tenant into the name of the target they make.
const tenantSeparator = "/"

// ErrGroup marks a --database value naming several targets, which a command acting on one database refuses.
var ErrGroup = errors.New("names several databases")

// tenantName is what a tenant may be called: something a DSN, a schema and a directory can all carry unquoted.
var tenantName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]*$`)

// Named is one target: the name --database selects it by, and what it resolved to.
type Named struct {
	// Name is the key migr.yaml holds it under, or that key and its tenant joined by a slash.
	Name string
	// Database is what it resolved to, every placeholder replaced.
	Database Database
}

// Templated reports a database entry that is expanded once per tenant rather than being a target itself.
func (d Database) Templated() bool {
	return len(d.Tenants) > 0
}

// forTenant returns the target one tenant of a templated entry makes, every placeholder replaced by its name.
func (d Database) forTenant(tenant string) Database {
	expand := func(s string) string { return strings.ReplaceAll(s, Placeholder, tenant) }

	resolved := d
	resolved.Tenants = nil
	resolved.DSN = Secret(expand(d.DSN.Reveal()))
	resolved.Schema = expand(d.Schema)
	resolved.Environment = expand(d.Environment)

	if len(d.Replicas) > 0 {
		resolved.Replicas = make([]Secret, 0, len(d.Replicas))
		for _, replica := range d.Replicas {
			resolved.Replicas = append(resolved.Replicas, Secret(expand(replica.Reveal())))
		}
	}

	return resolved
}

// expanded returns the targets one entry makes: itself, or one per tenant in the order migr.yaml lists them.
func (c *Config) expanded(key string) []Named {
	db := c.Databases[key]
	if !db.Templated() {
		return []Named{{Name: key, Database: db}}
	}

	targets := make([]Named, 0, len(db.Tenants))
	for _, tenant := range db.Tenants {
		targets = append(targets, Named{Name: key + tenantSeparator + tenant, Database: db.forTenant(tenant)})
	}

	return targets
}

// Expanded returns every target migr.yaml defines, entries sorted by key and each templated one's tenants in their listed order.
func (c *Config) Expanded() []Named {
	var targets []Named

	for _, key := range sortedKeys(c.Databases) {
		targets = append(targets, c.expanded(key)...)
	}

	return targets
}

// Targets returns every target a --database value names, which is one for a plain database or a tenant and several for a group.
func (c *Config) Targets(name string) ([]Named, error) {
	switch {
	case name == AllDatabases:
		return c.Expanded(), nil
	case name == "":
		key, err := c.defaultKey()
		if err != nil {
			return nil, err
		}

		return c.expanded(key), nil
	case strings.Contains(name, tenantSeparator):
		return c.tenant(name)
	}

	if _, ok := c.Databases[name]; !ok {
		return nil, fmt.Errorf("--database %s: %w (this migr.yaml defines %s)", name, ErrNoDatabase,
			join(c.names()))
	}

	return c.expanded(name), nil
}

// tenant resolves one tenant of a templated entry, named as its key and the tenant joined by a slash.
func (c *Config) tenant(name string) ([]Named, error) {
	key, tenant, _ := strings.Cut(name, tenantSeparator)

	db, ok := c.Databases[key]
	if !ok || !slices.Contains(db.Tenants, tenant) {
		return nil, fmt.Errorf("--database %s: %w (this migr.yaml defines %s)", name, ErrNoDatabase,
			join(c.names()))
	}

	return []Named{{Name: name, Database: db.forTenant(tenant)}}, nil
}

// defaultKey is the entry an invocation naming no database means: the one called default, or the only one.
func (c *Config) defaultKey() (string, error) {
	if _, ok := c.Databases[DefaultDatabase]; ok {
		return DefaultDatabase, nil
	}

	if len(c.Databases) == 1 {
		return sortedKeys(c.Databases)[0], nil
	}

	return "", c.ambiguous()
}

// names lists everything --database accepts: each key, each tenant of a templated one, and all.
func (c *Config) names() []string {
	var named []string

	for _, key := range sortedKeys(c.Databases) {
		named = append(named, key)

		if c.Databases[key].Templated() {
			for _, target := range c.expanded(key) {
				named = append(named, target.Name)
			}
		}
	}

	return append(named, AllDatabases)
}

// validateTenants checks a templated entry: tenants a target can be named for, each once, and a template that tells them apart.
func validateTenants(v *validator, path string, db Database) {
	mentions := strings.Contains(db.DSN.Reveal(), Placeholder) || strings.Contains(db.Schema, Placeholder)

	if !db.Templated() {
		if mentions || strings.Contains(db.Environment, Placeholder) {
			v.add(path+".tenants", "is empty, and the entry spells %s, which only a tenant replaces -- list "+
				"the tenants it is expanded for, or remove the placeholder", Placeholder)
		}

		return
	}

	if !mentions {
		v.add(path+".tenants", "lists tenants, and neither dsn nor schema spells %s, so every tenant would "+
			"be the same database -- put %s where the tenant's database or schema name goes",
			Placeholder, Placeholder)
	}

	for i, tenant := range db.Tenants {
		at := fmt.Sprintf("%s.tenants[%d]", path, i)

		switch {
		case !tenantName.MatchString(tenant):
			v.add(at, "%q is not a tenant name: it replaces %s in a DSN, a schema and a directory, so it "+
				"is letters, digits, underscores and hyphens, not starting with a hyphen", tenant, Placeholder)
		case slices.Contains(db.Tenants[:i], tenant):
			v.add(at, "%q is listed twice, and once is what makes it a target", tenant)
		}
	}
}

// validateKey refuses a database key --database could not name unambiguously.
func validateKey(v *validator, key string) {
	switch {
	case key == AllDatabases:
		v.add("databases."+key, "is a name --database reserves for every database migr.yaml defines, so "+
			"rename this one")
	case strings.Contains(key, tenantSeparator):
		v.add("databases."+key, "holds a slash, which --database reads as a templated database and one of "+
			"its tenants, so rename it")
	}
}
