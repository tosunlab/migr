package config

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// tenantDocument is a whole migr.yaml whose databases block a test gives.
func tenantDocument(databases string) string {
	return "version: 1\nmigrations:\n  language: sql\ndatabases:\n" + databases
}

// schemaTenants is a templated entry over three schemas of one database, beside a plain one.
const schemaTenants = `  tenants:
    driver: postgres
    dsn: postgres://localhost/app
    schema: t_{tenant}
    environment: "{tenant}"
    replicas: ["postgres://replica/app?tenant={tenant}"]
    tenants: [acme, globex, initech]
  reporting:
    driver: postgres
    dsn: postgres://localhost/reports
`

func TestATemplatedDatabaseExpandsOncePerTenantWithEveryPlaceholderReplaced(t *testing.T) {
	cfg := loadString(t, tenantDocument(schemaTenants))

	targets, err := cfg.Targets("tenants")
	if err != nil {
		t.Fatalf("Targets: %v", err)
	}

	var names []string
	for _, target := range targets {
		names = append(names, target.Name)
	}

	if want := []string{"tenants/acme", "tenants/globex", "tenants/initech"}; !slices.Equal(names, want) {
		t.Fatalf("the group names %v, want %v in the order migr.yaml lists them", names, want)
	}

	globex := targets[1].Database
	if globex.Schema != "t_globex" || globex.Environment != "globex" || globex.DSN.Reveal() != "postgres://localhost/app" ||
		len(globex.Replicas) != 1 || globex.Replicas[0].Reveal() != "postgres://replica/app?tenant=globex" ||
		globex.Templated() {
		t.Errorf("tenants/globex resolved to %+v", globex)
	}
}

func TestEachNameDatabaseAcceptsSelectsWhatItSays(t *testing.T) {
	cfg := loadString(t, tenantDocument(schemaTenants))

	cases := map[string][]string{
		"all":            {"reporting", "tenants/acme", "tenants/globex", "tenants/initech"},
		"tenants/globex": {"tenants/globex"},
		"reporting":      {"reporting"},
	}

	for name, want := range cases {
		targets, err := cfg.Targets(name)
		if err != nil {
			t.Fatalf("Targets(%q): %v", name, err)
		}

		var got []string
		for _, target := range targets {
			got = append(got, target.Name)
		}

		if !slices.Equal(got, want) {
			t.Errorf("Targets(%q) = %v, want %v", name, got, want)
		}
	}

	for _, unknown := range []string{"tenants/umbrella", "nothing/acme", "reporting/acme"} {
		if _, err := cfg.Targets(unknown); !errors.Is(err, ErrNoDatabase) {
			t.Errorf("Targets(%q) = %v, want it refused as naming nothing", unknown, err)
		}
	}
}

func TestACommandActingOnOneDatabaseRefusesAGroup(t *testing.T) {
	cfg := loadString(t, tenantDocument(schemaTenants))

	for _, group := range []string{"tenants", "all"} {
		if _, _, err := cfg.Target(group); !errors.Is(err, ErrGroup) {
			t.Errorf("Target(%q) = %v, want ErrGroup", group, err)
		}
	}

	if name, db, err := cfg.Target("tenants/acme"); err != nil || name != "tenants/acme" || db.Schema != "t_acme" {
		t.Errorf("Target(tenants/acme) = %q, %+v, %v", name, db, err)
	}
}

func TestATemplatedDatabaseIsRefusedWhereItCannotTellItsTenantsApart(t *testing.T) {
	cases := map[string]struct{ databases, path, says string }{
		"no placeholder": {
			"  t:\n    driver: postgres\n    dsn: postgres://h/app\n    tenants: [a, b]\n",
			"databases.t.tenants", "every tenant would be the same database",
		},
		"a placeholder and no tenants": {
			"  t:\n    driver: postgres\n    dsn: postgres://h/app_{tenant}\n",
			"databases.t.tenants", "only a tenant replaces",
		},
		"a tenant named twice": {
			"  t:\n    driver: postgres\n    dsn: postgres://h/app_{tenant}\n    tenants: [a, b, a]\n",
			"databases.t.tenants[2]", "listed twice",
		},
		"a tenant no DSN can carry": {
			"  t:\n    driver: postgres\n    dsn: postgres://h/app_{tenant}\n    tenants: [a, \"b/c\"]\n",
			"databases.t.tenants[1]", "is not a tenant name",
		},
		"a key --database reserves": {
			"  all:\n    driver: postgres\n    dsn: postgres://h/app\n",
			"databases.all", "reserves",
		},
	}

	for name, one := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := parseString(tenantDocument(one.databases))

			said, found := fieldProblem(err, one.path)
			if !found || !strings.Contains(said, one.says) {
				t.Errorf("loading reported %v, want %s to say %q", err, one.path, one.says)
			}
		})
	}
}

func TestTheDefaultDatabaseMayBeAGroup(t *testing.T) {
	cfg := loadString(t, tenantDocument("  default:\n    driver: postgres\n    dsn: postgres://h/{tenant}\n"+
		"    tenants: [a, b]\n"))

	targets, err := cfg.Targets("")
	if err != nil || len(targets) != 2 {
		t.Fatalf("naming nothing selected %v (%v), want both tenants of the default entry", targets, err)
	}
}
